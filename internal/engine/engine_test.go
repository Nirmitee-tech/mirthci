package engine_test

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Nirmitee-tech/mirthci/internal/engine"
	"github.com/Nirmitee-tech/mirthci/internal/enginetest"
)

const seed = "../../test/integration/seed/"

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(seed + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func login(t *testing.T) (*enginetest.Fake, *engine.Client) {
	t.Helper()
	f := enginetest.New()
	t.Cleanup(f.Close)
	c, err := engine.New(engine.Options{URL: f.URL(), InsecureTLS: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Login("admin", "admin"); err != nil {
		t.Fatal(err)
	}
	return f, c
}

func TestFullCycle(t *testing.T) {
	f, c := login(t)
	if v, err := c.Version(); err != nil || v != "4.5.2" {
		t.Fatalf("version %q %v", v, err)
	}
	if id, err := c.ServerID(); err != nil || id == "" {
		t.Fatalf("server id %q %v", id, err)
	}
	const ch = "11111111-1111-4111-8111-111111111111"
	steps := []error{
		c.SaveChannel(ch, read(t, "channel-adt.xml"), false),
		c.SaveChannel(ch, read(t, "channel-adt.xml"), true),
		c.SaveTemplate("44444444-4444-4444-8444-444444444444", read(t, "template.xml")),
		c.SaveLibraries(read(t, "libraries.xml")),
		c.SaveLibraries(read(t, "libraries.xml")),
		c.SaveGroups(read(t, "groups.xml"), []byte("<set/>")),
		c.SaveAlert("66666666-6666-4666-8666-666666666666", read(t, "alert.xml"), false),
		c.SaveAlert("66666666-6666-4666-8666-666666666666", read(t, "alert.xml"), true),
		c.SaveConfigMap(read(t, "configmap.xml")),
		c.SaveGlobalScripts([]byte("<map/>")),
		c.Deploy([]string{ch}),
	}
	for i, err := range steps {
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
	}
	raw, err := c.Fetch()
	if err != nil {
		t.Fatal(err)
	}
	for name, part := range map[string][]byte{"channels": raw.Channels, "groups": raw.Groups, "libraries": raw.Libraries,
		"templates": raw.Templates, "alerts": raw.Alerts, "config map": raw.ConfigMap} {
		if !strings.Contains(string(part), "<id>") && name != "config map" {
			t.Errorf("%s holds no item: %s", name, part)
		}
	}
	if !strings.Contains(string(raw.Channels), "<revision>2</revision>") {
		t.Error("the second save did not raise the revision")
	}
	if !strings.Contains(string(raw.Templates), "<lastModified>") {
		t.Error("the fake did not add lastModified to the template")
	}
	st, err := c.Statuses()
	if err != nil || !strings.Contains(string(st), ch) {
		t.Fatalf("statuses %s %v", st, err)
	}
	if err := c.Undeploy([]string{ch}); err != nil || len(f.Deployed()) != 0 {
		t.Fatalf("undeploy: %v, deployed %v", err, f.Deployed())
	}
	for _, err := range []error{c.SaveGroups([]byte("<set/>"), []byte("<set><string>33333333-3333-4333-8333-333333333333</string></set>")),
		c.DeleteChannel(ch), c.DeleteTemplate("44444444-4444-4444-8444-444444444444"), c.DeleteAlert("66666666-6666-4666-8666-666666666666")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []string{"channels", "codeTemplates", "alerts", "channelgroups"} {
		if f.Has(k, ch) || f.Has(k, "33333333-3333-4333-8333-333333333333") {
			t.Errorf("%s was not removed", k)
		}
	}
}

func TestFailuresAreOneLine(t *testing.T) {
	f, c := login(t)
	check := func(err error, status int, want string) {
		t.Helper()
		var e *engine.Error
		if !errors.As(err, &e) {
			t.Fatalf("want *engine.Error, got %v", err)
		}
		if e.Status != status || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "\n") {
			t.Errorf("status %d, error %q; want status %d containing %q on one line", e.Status, err, status, want)
		}
	}
	// Wrong password.
	bad, _ := engine.New(engine.Options{URL: f.URL(), InsecureTLS: true})
	check(bad.Login("admin", "nope"), 401, "Incorrect username or password")
	// No session.
	_, err := bad.Fetch()
	check(err, 401, "not logged in")
	// Wrong URL: the path is not the API.
	wrong, _ := engine.New(engine.Options{URL: f.Server.URL + "/wrong", InsecureTLS: true})
	check(wrong.Login("admin", "admin"), 404, "HTTP 404")
	// Certificate that cannot be checked.
	strict, _ := engine.New(engine.Options{URL: f.URL()})
	check(strict.Login("admin", "admin"), 0, "no answer from the engine")
	// Engine error with a message.
	f.FailOn("POST /channels/_deploy", 500)
	check(c.Deploy([]string{"x"}), 500, `forced "failure"`)
	f.FailOn("POST /channels/_deploy", 0)
	for path, status := range map[string]int{"GET /channels": 403, "GET /alerts": 404, "GET /server/configurationMap": 502} {
		f.FailOn(path, status)
		_, err := c.Fetch()
		check(err, status, "read ")
		f.FailOn(path, 0)
	}
	// HTTP 200 with false is a refused save.
	for _, p := range []string{"POST /channels", "PUT /codeTemplateLibraries", "POST /channelgroups/_bulkUpdate"} {
		f.RefuseOn(p, true)
	}
	check(c.SaveChannel("x", read(t, "channel-adt.xml"), false), 200, "refused the save")
	check(c.SaveLibraries(read(t, "libraries.xml")), 200, "refused the save")
	check(c.SaveGroups(read(t, "groups.xml"), []byte("<set/>")), 200, "refused the save")
	// Bad XML is an engine error.
	check(c.SaveTemplate("x", []byte("<broken")), 500, "HTTP 500")
	check(c.SaveAlert("x", []byte("<alertModel/>"), true), 500, "HTTP 500")
}

func TestServerDown(t *testing.T) {
	f := enginetest.New()
	c, _ := engine.New(engine.Options{URL: f.URL(), InsecureTLS: true})
	f.Close()
	err := c.Login("admin", "admin")
	if err == nil || !strings.Contains(err.Error(), "no answer from the engine") || strings.Contains(err.Error(), "\n") {
		t.Errorf("error = %v", err)
	}
}

func TestBadURL(t *testing.T) {
	for _, u := range []string{"", "localhost:8443", "ftp://x/api", "https://", "://"} {
		if _, err := engine.New(engine.Options{URL: u}); err == nil {
			t.Errorf("URL %q was accepted", u)
		}
	}
}
