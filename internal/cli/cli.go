// Package cli is the mirthci command line. Run is the whole program, so tests
// can call it without starting a process.
package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Nirmitee-tech/mirthci/internal/apply"
	"github.com/Nirmitee-tech/mirthci/internal/engine"
	"github.com/Nirmitee-tech/mirthci/internal/layout"
	"github.com/Nirmitee-tech/mirthci/internal/plan"
	"github.com/Nirmitee-tech/mirthci/internal/state"
)

// Version is set at build time.
var Version = "dev"

// Exit codes.
const (
	ExitOK      = 0
	ExitFailed  = 1
	ExitChanges = 2 // verify or drift found a difference
)

const usage = `mirthci keeps a Mirth Connect or Open Integration Engine server in step with Git.

Usage: mirthci <command> [flags]

  init       write the starting files for an environment
  import     copy the engine's configuration into files
  validate   check the files without an engine
  plan       show what apply would change, and write it to a plan file
  apply      carry out a plan file
  verify     check that the engine equals the files (exit 2 if not)
  drift      check for changes made on the engine since the last apply (exit 2 if any)
  rollback   put the engine back to how it was before the last apply
  version    print the version

Flags for every command:
  --dir DIR   the folder that holds the files (default ".")
  --env NAME  the environment (default "dev")
  --json      print the result as JSON

Run "mirthci <command> -h" for the flags of one command.
The password is read from the variable named in environments/<env>/env.yaml
(default MIRTHCI_PASSWORD).
`

// Change is one difference or one applied step, for the report.
type Change struct {
	Action string     `json:"action"`
	Kind   state.Kind `json:"kind"`
	ID     string     `json:"id"`
	Name   string     `json:"name"`
}

// Report is what every command prints.
type Report struct {
	Command  string           `json:"command"`
	OK       bool             `json:"ok"`
	ExitCode int              `json:"exit_code"`
	Env      string           `json:"env,omitempty"`
	Message  string           `json:"message"`
	Changes  []Change         `json:"changes,omitempty"`
	Problems []layout.Problem `json:"problems,omitempty"`
	Deployed []string         `json:"deployed,omitempty"`
	Warnings []string         `json:"warnings,omitempty"`
	PlanFile string           `json:"plan_file,omitempty"`
}

type command struct {
	name   string
	dir    string
	env    string
	asJSON bool
	fs     *flag.FlagSet
	getenv func(string) string
	rep    Report
	cfg    envConfig
}

type envConfig struct {
	Server      string
	Username    string
	PasswordEnv string
	InsecureTLS bool
	ConfigMap   bool
}

// Run executes one command line and returns the exit code.
func Run(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, usage)
		return ExitOK
	}
	if args[0] == "version" || args[0] == "--version" {
		fmt.Fprintln(stdout, "mirthci "+Version)
		return ExitOK
	}
	run, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "mirthci: %q is not a command. Run \"mirthci help\".\n", args[0])
		return ExitFailed
	}
	c := &command{name: args[0], getenv: getenv, fs: flag.NewFlagSet(args[0], flag.ContinueOnError)}
	c.fs.SetOutput(stderr)
	c.fs.StringVar(&c.dir, "dir", ".", "the folder that holds the files")
	c.fs.StringVar(&c.env, "env", "dev", "the environment")
	c.fs.BoolVar(&c.asJSON, "json", false, "print the result as JSON")
	c.rep.Command = c.name
	err := run(c, args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return ExitOK
	}
	c.rep.Env = c.env
	if err != nil {
		c.rep.OK, c.rep.ExitCode, c.rep.Message = false, ExitFailed, err.Error()
	} else if c.rep.ExitCode == ExitOK {
		c.rep.OK = true
	}
	c.print(stdout, stderr)
	return c.rep.ExitCode
}

func (c *command) print(stdout, stderr io.Writer) {
	if c.asJSON {
		b, _ := json.MarshalIndent(c.rep, "", "  ")
		fmt.Fprintln(stdout, string(b))
		return
	}
	for _, p := range c.rep.Problems {
		fmt.Fprintln(stdout, "  problem  "+p.String())
	}
	for _, ch := range c.rep.Changes {
		fmt.Fprintf(stdout, "  %-8s %-22s %s  (%s)\n", ch.Action, ch.Kind, ch.Name, ch.ID)
	}
	for _, id := range c.rep.Deployed {
		fmt.Fprintln(stdout, "  deployed "+id)
	}
	for _, w := range c.rep.Warnings {
		fmt.Fprintln(stdout, "  warning  "+w)
	}
	if c.rep.ExitCode == ExitFailed {
		fmt.Fprintln(stderr, "mirthci "+c.name+": "+c.rep.Message)
		return
	}
	fmt.Fprintln(stdout, c.rep.Message)
}

// parse reads the flags. It accepts flags before and after file arguments and
// returns the file arguments.
func (c *command) parse(args []string) ([]string, error) {
	var rest []string
	for {
		if err := c.fs.Parse(args); err != nil {
			return nil, err
		}
		if c.fs.NArg() == 0 {
			return rest, nil
		}
		rest = append(rest, c.fs.Arg(0))
		args = c.fs.Args()[1:]
	}
}

func (c *command) noArgs(args []string) error {
	rest, err := c.parse(args)
	if err == nil && len(rest) > 0 {
		err = fmt.Errorf("%q is not expected here", rest[0])
	}
	return err
}

func (c *command) envFile() string { return filepath.Join(c.dir, "environments", c.env, "env.yaml") }

// stateDir holds what MirthCI records about one environment. It is not for Git.
func (c *command) stateDir() string { return filepath.Join(c.dir, ".mirthci", c.env) }

// readKeyValues reads the "key: value" lines of a settings file. It is not a
// YAML parser: it knows one level of plain keys, comments and quoted values.
func readKeyValues(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for i, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(key) == "" {
			return nil, fmt.Errorf("%s line %d: expected \"key: value\"", path, i+1)
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		out[strings.TrimSpace(key)] = value
	}
	return out, nil
}

func (c *command) loadEnv() error {
	kv, err := readKeyValues(c.envFile())
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("environment %q is not set up: %s is missing. Run \"mirthci init --env %s\"", c.env, c.envFile(), c.env)
	}
	if err != nil {
		return err
	}
	c.cfg = envConfig{PasswordEnv: "MIRTHCI_PASSWORD", ConfigMap: true}
	for k, v := range kv {
		switch k {
		case "server":
			c.cfg.Server = v
		case "username":
			c.cfg.Username = v
		case "password_env":
			c.cfg.PasswordEnv = v
		case "insecure_tls":
			c.cfg.InsecureTLS = v == "true"
		case "config_map":
			c.cfg.ConfigMap = v != "false"
		default:
			return fmt.Errorf("%s: %q is not a known setting", c.envFile(), k)
		}
	}
	return nil
}

func (c *command) connect() (*engine.Client, error) {
	if err := c.loadEnv(); err != nil {
		return nil, err
	}
	if c.cfg.Server == "" || c.cfg.Username == "" {
		return nil, fmt.Errorf("%s must set server and username", c.envFile())
	}
	password := c.getenv(c.cfg.PasswordEnv)
	if password == "" {
		return nil, fmt.Errorf("the password is not set: put it in the variable %s", c.cfg.PasswordEnv)
	}
	cl, err := engine.New(engine.Options{URL: c.cfg.Server, InsecureTLS: c.cfg.InsecureTLS})
	if err != nil {
		return nil, err
	}
	return cl, cl.Login(c.cfg.Username, password)
}

func (c *command) managed(s state.State) state.State {
	if !c.cfg.ConfigMap {
		return s.Without(state.ConfigMap)
	}
	return s
}

func (c *command) observe(cl *engine.Client) (state.State, error) {
	raw, err := cl.Fetch()
	if err != nil {
		return state.State{}, err
	}
	s, err := state.FromServer(raw)
	return c.managed(s), err
}

func (c *command) desired() (state.State, error) {
	s, problems := layout.Read(c.dir, c.env)
	if len(problems) > 0 {
		c.rep.Problems = problems
		return s, fmt.Errorf("the files have %d problem(s). Fix them, then run again", len(problems))
	}
	return c.managed(s), nil
}

func changes(steps []plan.Step, words map[plan.Action]string) []Change {
	out := make([]Change, 0, len(steps))
	for _, s := range steps {
		out = append(out, Change{Action: words[s.Action], Kind: s.Kind, ID: s.ID, Name: s.Name})
	}
	return out
}

var planWords = map[plan.Action]string{plan.Create: "create", plan.Update: "update", plan.Delete: "delete"}

var commands = map[string]func(*command, []string) error{
	"init": cmdInit, "import": cmdImport, "validate": cmdValidate, "plan": cmdPlan,
	"apply": cmdApply, "verify": cmdVerify, "drift": cmdDrift, "rollback": cmdRollback,
}

func cmdInit(c *command, args []string) error {
	server := c.fs.String("server", "https://localhost:8443/api", "the engine's API URL")
	username := c.fs.String("username", "admin", "the engine user")
	insecure := c.fs.Bool("insecure-tls", false, "accept a certificate that cannot be checked")
	if err := c.noArgs(args); err != nil {
		return err
	}
	if _, err := os.Stat(c.envFile()); err == nil {
		return fmt.Errorf("%s exists already. Edit it, or pick another --env", c.envFile())
	}
	files := map[string]string{
		filepath.Join(c.dir, "mirthci.yaml"):   "# MirthCI project file.\nformat: 1\n",
		filepath.Join(c.dir, ".gitignore"):     "# What MirthCI records about each server. Not for Git.\n.mirthci/\n",
		filepath.Join(c.dir, ".gitattributes"): "# Scripts must reach the engine byte for byte, so Git must not change line ends.\n* -text\n",
	}
	for path, content := range files {
		if _, err := os.Stat(path); err == nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return err
		}
	}
	env := fmt.Sprintf("# Settings for the %s environment. Never put a password in this file.\nserver: %s\nusername: %s\n"+
		"# Name of the variable that holds the password.\npassword_env: MIRTHCI_PASSWORD\n"+
		"# true accepts a certificate that cannot be checked. Use it only for a test engine.\ninsecure_tls: %t\n"+
		"# false leaves the configuration map of this server alone.\nconfig_map: true\n", c.env, *server, *username, *insecure)
	if err := os.MkdirAll(filepath.Dir(c.envFile()), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(c.envFile(), []byte(env), 0o644); err != nil {
		return err
	}
	c.rep.Message = fmt.Sprintf("Environment %q is ready. Set MIRTHCI_PASSWORD, then run \"mirthci import --env %s\".", c.env, c.env)
	return nil
}

func cmdImport(c *command, args []string) error {
	if err := c.noArgs(args); err != nil {
		return err
	}
	cl, err := c.connect()
	if err != nil {
		return err
	}
	s, err := c.observe(cl)
	if err != nil {
		return err
	}
	if err := layout.Write(c.dir, c.env, s); err != nil {
		return err
	}
	c.rep.Message = fmt.Sprintf("Imported %d channel(s), %d code template(s) and %d alert(s) into %s.",
		len(s.Of(state.Channel)), len(s.Of(state.Template)), len(s.Of(state.Alert)), c.dir)
	return nil
}

func cmdValidate(c *command, args []string) error {
	if err := c.noArgs(args); err != nil {
		return err
	}
	c.cfg.ConfigMap = true
	s, err := c.desired()
	if err != nil {
		return err
	}
	c.rep.Message = fmt.Sprintf("The files are valid: %d object(s).", len(s.Objects))
	return nil
}

// compare reads both sides and returns the steps from the engine to the files.
func (c *command) compare() (*engine.Client, state.State, []plan.Step, error) {
	cl, err := c.connect()
	if err != nil {
		return nil, state.State{}, nil, err
	}
	want, err := c.desired()
	if err != nil {
		return nil, state.State{}, nil, err
	}
	observed, err := c.observe(cl)
	if err != nil {
		return nil, state.State{}, nil, err
	}
	return cl, observed, plan.Diff(want, observed), nil
}

func cmdPlan(c *command, args []string) error {
	out := c.fs.String("out", "plan.json", "where to write the plan")
	if err := c.noArgs(args); err != nil {
		return err
	}
	cl, _, steps, err := c.compare()
	if err != nil {
		return err
	}
	p := plan.Plan{Format: plan.Format, Env: c.env, Steps: steps, Created: time.Now().UTC().Format(time.RFC3339)}
	if p.ServerID, err = cl.ServerID(); err != nil {
		return err
	}
	if p.EngineVersion, err = cl.Version(); err != nil {
		return err
	}
	if err := plan.Write(*out, p); err != nil {
		return err
	}
	c.rep.PlanFile = *out
	c.rep.Changes = changes(steps, planWords)
	if len(steps) == 0 {
		c.rep.Message = "No changes. The engine equals the files."
		return nil
	}
	c.rep.Message = fmt.Sprintf("Plan: %d change(s), of which %d delete. Written to %s.", len(steps), p.Deletes(), *out)
	return nil
}

func (c *command) snapshotDir() string { return filepath.Join(c.stateDir(), "snapshots") }

func (c *command) appliedFile() string { return filepath.Join(c.stateDir(), "applied.json") }

// execute snapshots the engine, applies the plan and records the result.
func (c *command) execute(cl *engine.Client, p plan.Plan, observed state.State, opt apply.Options) error {
	if stale := p.Stale(observed); len(stale) == 0 && (p.Deletes() == 0 || opt.AllowDelete) && len(p.Steps) > 0 {
		name := time.Now().UTC().Format("20060102T150405.000000000Z") + ".json"
		if err := state.Save(filepath.Join(c.snapshotDir(), name), observed); err != nil {
			return fmt.Errorf("cannot save the snapshot, so nothing was applied: %w", err)
		}
	}
	res, err := apply.Run(cl, p, observed, opt)
	c.rep.Changes = changes(res.Applied, map[plan.Action]string{plan.Create: "created", plan.Update: "updated", plan.Delete: "deleted"})
	c.rep.Deployed = res.Deployed
	if err != nil {
		if len(res.Applied) > 0 {
			return fmt.Errorf("stopped after %d of %d step(s): %w. Run \"mirthci rollback\" to undo the finished steps", len(res.Applied), len(p.Steps), err)
		}
		return err
	}
	after, err := c.observe(cl)
	if err != nil {
		return err
	}
	if err := state.Save(c.appliedFile(), after); err != nil {
		return err
	}
	// The engine may rewrite what it was sent, for example by adding default
	// fields to a channel written by hand. Say so, because verify will show it.
	for _, s := range plan.Diff(p.Target(observed), after) {
		c.rep.Warnings = append(c.rep.Warnings, fmt.Sprintf("the engine stored %s %q in a different form than the files. Run import to take the engine's form.", s.Kind, s.Name))
	}
	return nil
}

func cmdApply(c *command, args []string) error {
	allowDelete := c.fs.Bool("allow-delete", false, "let the plan delete from the engine")
	deploy := c.fs.Bool("deploy", false, "deploy the changed channels after saving")
	rest, err := c.parse(args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return errors.New("give one plan file: mirthci apply plan.json")
	}
	p, err := plan.Read(rest[0])
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("the plan file %s does not exist", rest[0])
	}
	if err != nil {
		return err
	}
	c.env = p.Env
	cl, err := c.connect()
	if err != nil {
		return err
	}
	id, err := cl.ServerID()
	if err != nil {
		return err
	}
	if id != p.ServerID {
		return fmt.Errorf("this plan was made for server %s, and environment %q now points at server %s. Make a new plan", p.ServerID, c.env, id)
	}
	observed, err := c.observe(cl)
	if err != nil {
		return err
	}
	if err := c.execute(cl, p, observed, apply.Options{AllowDelete: *allowDelete, Deploy: *deploy}); err != nil {
		return err
	}
	c.rep.Message = fmt.Sprintf("Applied %d change(s), deployed %d channel(s).", len(c.rep.Changes), len(c.rep.Deployed))
	return nil
}

func (c *command) differences(steps []plan.Step, words map[plan.Action]string, same, differ string) {
	c.rep.Changes = changes(steps, words)
	if len(steps) == 0 {
		c.rep.Message = same
		return
	}
	c.rep.ExitCode = ExitChanges
	c.rep.Message = fmt.Sprintf(differ, len(steps))
}

func cmdVerify(c *command, args []string) error {
	if err := c.noArgs(args); err != nil {
		return err
	}
	_, _, steps, err := c.compare()
	if err != nil {
		return err
	}
	c.differences(steps, map[plan.Action]string{plan.Create: "missing", plan.Update: "differs", plan.Delete: "extra"},
		"The engine equals the files.", "The engine differs from the files in %d object(s).")
	return nil
}

func cmdDrift(c *command, args []string) error {
	if err := c.noArgs(args); err != nil {
		return err
	}
	cl, err := c.connect()
	if err != nil {
		return err
	}
	applied, err := state.Load(c.appliedFile())
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("no apply is recorded for environment %q, so there is nothing to compare with. Use verify to compare with the files", c.env)
	}
	if err != nil {
		return err
	}
	observed, err := c.observe(cl)
	if err != nil {
		return err
	}
	// Steps run from the engine to the recorded state, so a "create" step means
	// the object was removed on the engine.
	c.differences(plan.Diff(c.managed(applied), observed), map[plan.Action]string{plan.Create: "removed", plan.Update: "changed", plan.Delete: "added"},
		"No drift. Nobody changed the engine since the last apply.", "Drift: %d object(s) changed on the engine since the last apply.")
	return nil
}

func cmdRollback(c *command, args []string) error {
	deploy := c.fs.Bool("deploy", false, "deploy the restored channels")
	if err := c.noArgs(args); err != nil {
		return err
	}
	entries, _ := os.ReadDir(c.snapshotDir())
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		return fmt.Errorf("no snapshot exists for environment %q. A snapshot is taken by each apply", c.env)
	}
	sort.Strings(names)
	snap, err := state.Load(filepath.Join(c.snapshotDir(), names[len(names)-1]))
	if err != nil {
		return err
	}
	cl, err := c.connect()
	if err != nil {
		return err
	}
	observed, err := c.observe(cl)
	if err != nil {
		return err
	}
	p := plan.Plan{Format: plan.Format, Env: c.env, Steps: plan.Diff(c.managed(snap), observed)}
	if len(p.Steps) == 0 {
		c.rep.Message = "Nothing to undo. The engine equals the last snapshot."
		return nil
	}
	if err := c.execute(cl, p, observed, apply.Options{AllowDelete: true, Deploy: *deploy}); err != nil {
		return err
	}
	c.rep.Message = fmt.Sprintf("Rolled back %d change(s) to the snapshot %s.", len(c.rep.Changes), strings.TrimSuffix(names[len(names)-1], ".json"))
	return nil
}
