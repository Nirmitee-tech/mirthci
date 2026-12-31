// Package enginetest is an in-memory stand-in for the engine's REST API, for
// unit tests. It copies the behaviour seen on real 4.5.2 engines: the paths,
// the status codes, the revision that goes up on every save, and the
// lastModified field the engine adds. It is not proof of how a real engine
// behaves. The integration tests are.
package enginetest

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/Nirmitee-tech/mirthci/internal/xmlx"
)

// Fake is one pretend engine.
type Fake struct {
	*httptest.Server
	Username, Password string

	mu        sync.Mutex
	items     map[string]map[string]*xmlx.Node // kind -> id -> node
	globals   []byte
	configMap []byte
	deployed  map[string]bool
	fail      map[string]int // "METHOD /path" -> status
	refuse    map[string]bool
	Calls     []string
	clock     int
}

const defaultGlobals = `<map>
  <entry>
    <string>Undeploy</string>
    <string>return;</string>
  </entry>
  <entry>
    <string>Postprocessor</string>
    <string>return;</string>
  </entry>
  <entry>
    <string>Deploy</string>
    <string>return;</string>
  </entry>
  <entry>
    <string>Preprocessor</string>
    <string>return message;</string>
  </entry>
</map>`

// New starts a fake engine with the user admin and the password admin.
func New() *Fake {
	f := &Fake{Username: "admin", Password: "admin", items: map[string]map[string]*xmlx.Node{},
		globals: []byte(defaultGlobals), configMap: []byte("<map/>"), deployed: map[string]bool{},
		fail: map[string]int{}, refuse: map[string]bool{}}
	for _, k := range []string{"channels", "codeTemplates", "codeTemplateLibraries", "channelgroups", "alerts"} {
		f.items[k] = map[string]*xmlx.Node{}
	}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	return f
}

// URL returns the API base URL.
func (f *Fake) URL() string { return f.Server.URL + "/api" }

// FailOn makes the next calls to "METHOD /path" answer with the status.
// A status of 0 removes the rule.
func (f *Fake) FailOn(methodAndPath string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if status == 0 {
		delete(f.fail, methodAndPath)
		return
	}
	f.fail[methodAndPath] = status
}

// RefuseOn makes save calls to "METHOD /path" answer HTTP 200 with false.
func (f *Fake) RefuseOn(methodAndPath string, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refuse[methodAndPath] = on
}

// Deployed reports the ids of deployed channels, sorted.
func (f *Fake) Deployed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var ids []string
	for id := range f.deployed {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Edit changes a stored item the way a person would in the Administrator.
// Kind is one of channels, codeTemplates, codeTemplateLibraries,
// channelgroups, alerts.
func (f *Fake) Edit(kind, id string, fn func(n *xmlx.Node)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.items[kind][id]
	if n == nil {
		panic("enginetest: no " + kind + " " + id)
	}
	fn(n)
	f.touch(kind, n)
}

// Has reports whether the item exists.
func (f *Fake) Has(kind, id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.items[kind][id] != nil
}

func (f *Fake) touch(kind string, n *xmlx.Node) {
	rev := n.Child("revision")
	if rev != nil {
		v, _ := strconv.Atoi(rev.Value())
		rev.SetValue(strconv.Itoa(v + 1))
	}
	if kind == "channels" || kind == "alerts" || rev == nil {
		return
	}
	n.Remove("lastModified")
	f.clock++
	lm, _ := xmlx.Parse([]byte(fmt.Sprintf("<lastModified><time>%d</time><timezone>Etc/UTC</timezone></lastModified>", 1798684000000+f.clock)))
	for i, c := range n.Children {
		if c == rev {
			n.Children = append(n.Children[:i+1], append([]*xmlx.Node{lm}, n.Children[i+1:]...)...)
			break
		}
	}
}

func (f *Fake) list(kind string) []byte {
	root := &xmlx.Node{Name: "list", SelfClosed: true}
	ids := make([]string, 0, len(f.items[kind]))
	for id := range f.items[kind] {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		root.Children = append(root.Children, f.items[kind][id])
	}
	return xmlx.Format(root)
}

func (f *Fake) store(kind string, n *xmlx.Node) {
	id := n.Child("id").Value()
	if old := f.items[kind][id]; old != nil && n.Child("revision") != nil {
		n.Child("revision").SetValue(old.Child("revision").Value())
	}
	f.items[kind][id] = n
	f.touch(kind, n)
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/api")
	key := r.Method + " " + path
	f.Calls = append(f.Calls, key)
	body, _ := io.ReadAll(r.Body)
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		http.Error(w, "<html>not found</html>", http.StatusNotFound)
		return
	}
	if r.Header.Get("X-Requested-With") == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if status := f.fail[key]; status != 0 {
		w.WriteHeader(status)
		fmt.Fprint(w, "<com.mirth.connect.donkey.server.DeployException>\n  <detailMessage>forced &quot;failure&quot;</detailMessage>\n</com.mirth.connect.donkey.server.DeployException>")
		return
	}
	if key == "POST /users/_login" {
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		r.ParseForm()
		if r.PostForm.Get("username") != f.Username || r.PostForm.Get("password") != f.Password {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, "<com.mirth.connect.model.LoginStatus>\n  <status>FAIL</status>\n  <message>Incorrect username or password.</message>\n</com.mirth.connect.model.LoginStatus>")
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "ok", Path: "/"})
		fmt.Fprint(w, "<com.mirth.connect.model.LoginStatus>\n  <status>SUCCESS</status>\n</com.mirth.connect.model.LoginStatus>")
		return
	}
	if ck, err := r.Cookie("JSESSIONID"); err != nil || ck.Value != "ok" {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, "<html><body>401</body></html>")
		return
	}
	answer := func(ok bool) {
		if f.refuse[key] {
			ok = false
		}
		fmt.Fprintf(w, "<boolean>%t</boolean>", ok)
	}
	parse := func(b []byte) *xmlx.Node {
		n, err := xmlx.Parse(b)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return nil
		}
		return n
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	kind := parts[0]
	switch {
	case key == "GET /server/version":
		fmt.Fprint(w, "4.5.2")
	case key == "GET /server/id":
		fmt.Fprint(w, "fake-server-id")
	case key == "GET /server/globalScripts":
		w.Write(f.globals)
	case key == "PUT /server/globalScripts":
		f.globals = body
		w.WriteHeader(http.StatusNoContent)
	case key == "GET /server/configurationMap":
		w.Write(f.configMap)
	case key == "PUT /server/configurationMap":
		f.configMap = body
		w.WriteHeader(http.StatusNoContent)
	case key == "GET /channels/statuses":
		root := &xmlx.Node{Name: "list", SelfClosed: true}
		for id := range f.deployed {
			st, _ := xmlx.Parse([]byte("<dashboardStatus><channelId>" + id + "</channelId><state>STARTED</state></dashboardStatus>"))
			root.Children = append(root.Children, st)
		}
		w.Write(xmlx.Format(root))
	case key == "POST /channels/_deploy" || key == "POST /channels/_undeploy":
		n := parse(body)
		if n == nil {
			return
		}
		for _, c := range n.Children {
			if key == "POST /channels/_deploy" && f.items["channels"][c.Value()] != nil {
				f.deployed[c.Value()] = true
			} else {
				delete(f.deployed, c.Value())
			}
		}
		w.WriteHeader(http.StatusNoContent)
	case key == "POST /channelgroups/_bulkUpdate":
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
		read := func(name string) *xmlx.Node {
			fh := r.MultipartForm.File[name]
			if len(fh) == 0 {
				return nil
			}
			fl, _ := fh[0].Open()
			b, _ := io.ReadAll(fl)
			return parse(b)
		}
		set, removed := read("channelGroups"), read("removedChannelGroupIds")
		if set == nil || removed == nil {
			return
		}
		if !f.refuse[key] {
			for _, g := range set.Children {
				f.store("channelgroups", g)
			}
			for _, id := range removed.Children {
				delete(f.items["channelgroups"], id.Value())
			}
		}
		answer(true)
	case r.Method == http.MethodGet && len(parts) == 1 && f.items[kind] != nil:
		w.Write(f.list(kind))
	case key == "PUT /codeTemplateLibraries":
		n := parse(body)
		if n == nil {
			return
		}
		if !f.refuse[key] {
			old := f.items[kind]
			f.items[kind] = map[string]*xmlx.Node{}
			for _, lib := range n.Children {
				id := lib.Child("id").Value()
				if o := old[id]; o != nil {
					f.items[kind][id] = o
				}
				f.store(kind, lib)
			}
		}
		answer(true)
	case (key == "POST /channels" || key == "POST /alerts") || (r.Method == http.MethodPut && len(parts) == 2 && f.items[kind] != nil):
		n := parse(body)
		if n == nil {
			return
		}
		if n.Child("id") == nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if !f.refuse[key] && !f.refuse[r.Method+" /"+kind] {
			f.store(kind, n)
		}
		if kind == "alerts" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if f.refuse[r.Method+" /"+kind] {
			fmt.Fprint(w, "<boolean>false</boolean>")
			return
		}
		answer(true)
	case r.Method == http.MethodDelete && len(parts) == 2 && f.items[kind] != nil:
		delete(f.items[kind], parts[1])
		if kind == "channels" {
			delete(f.deployed, parts[1])
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}
