// Package engine talks to the REST API of Mirth Connect and Open Integration
// Engine. It moves bytes and reports failures. It does not interpret the XML.
package engine

import (
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/textproto"
	"net/url"
	"strings"
	"time"
)

// Client is a logged-in session with one engine.
type Client struct {
	base string
	http *http.Client
}

// Options sets how the client connects.
type Options struct {
	URL         string // for example https://host:8443/api
	InsecureTLS bool   // accept a certificate that cannot be checked
	Timeout     time.Duration
}

// Error is a failed call. Its text fits on one line.
type Error struct {
	Op     string // what was attempted, in plain words
	Status int    // HTTP status, or 0 when there was no answer
	Detail string
}

func (e *Error) Error() string {
	switch {
	case e.Status == 0:
		return fmt.Sprintf("%s: no answer from the engine: %s", e.Op, e.Detail)
	case e.Detail == "":
		return fmt.Sprintf("%s: the engine answered HTTP %d", e.Op, e.Status)
	}
	return fmt.Sprintf("%s: the engine answered HTTP %d: %s", e.Op, e.Status, e.Detail)
}

// New returns a client that is not logged in yet.
func New(o Options) (*Client, error) {
	u, err := url.Parse(o.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("server URL %q is not valid: use the form https://host:8443/api", o.URL)
	}
	jar, _ := cookiejar.New(nil)
	if o.Timeout == 0 {
		o.Timeout = 60 * time.Second
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: o.InsecureTLS} //nolint:gosec // the user asked for it
	return &Client{base: strings.TrimRight(o.URL, "/"), http: &http.Client{Jar: jar, Timeout: o.Timeout, Transport: tr}}, nil
}

const accept = "application/xml, application/json;q=0.9, */*;q=0.1"

func (c *Client) do(op, method, path, contentType string, body []byte) ([]byte, error) {
	req, err := http.NewRequest(method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, &Error{Op: op, Detail: err.Error()}
	}
	req.Header.Set("X-Requested-With", "mirthci")
	req.Header.Set("Accept", accept)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, &Error{Op: op, Detail: err.Error()}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, &Error{Op: op, Detail: err.Error()}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &Error{Op: op, Status: resp.StatusCode, Detail: detail(resp.StatusCode, data)}
	}
	return data, nil
}

// detail picks the part of an error answer that helps a person.
func detail(status int, body []byte) string {
	s := string(body)
	for _, tag := range []string{"message", "detailMessage"} {
		if i := strings.Index(s, "<"+tag+">"); i >= 0 {
			rest := s[i+len(tag)+2:]
			if j := strings.Index(rest, "</"+tag+">"); j > 0 {
				return oneLine(rest[:j])
			}
		}
	}
	switch status {
	case http.StatusUnauthorized:
		return "not logged in, or the session ended"
	case http.StatusForbidden:
		return "this user is not allowed to do that"
	case http.StatusNotFound:
		return "not found: check that the URL ends with /api"
	}
	if strings.Contains(s, "<html") {
		return ""
	}
	return oneLine(s)
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	r := strings.NewReplacer("&quot;", `"`, "&apos;", "'", "&lt;", "<", "&gt;", ">", "&amp;", "&")
	s = r.Replace(s)
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}

// Login starts the session.
func (c *Client) Login(username, password string) error {
	form := url.Values{"username": {username}, "password": {password}}.Encode()
	_, err := c.do("log in", http.MethodPost, "/users/_login", "application/x-www-form-urlencoded", []byte(form))
	return err
}

func (c *Client) text(op, path string) (string, error) {
	b, err := c.do(op, http.MethodGet, path, "", nil)
	return strings.TrimSpace(string(b)), err
}

// Version returns the engine version, for example 4.5.2.
func (c *Client) Version() (string, error) {
	return c.text("read the engine version", "/server/version")
}

// ServerID returns the engine's own identifier.
func (c *Client) ServerID() (string, error) { return c.text("read the server id", "/server/id") }

// Raw holds the engine's answers for everything this tool manages.
type Raw struct {
	Channels, Groups, Libraries, Templates, Alerts, GlobalScripts, ConfigMap []byte
}

// Fetch reads everything this tool manages.
func (c *Client) Fetch() (Raw, error) {
	var r Raw
	for _, g := range []struct {
		dst  *[]byte
		what string
		path string
	}{
		{&r.Channels, "channels", "/channels"},
		{&r.Groups, "channel groups", "/channelgroups"},
		{&r.Libraries, "code template libraries", "/codeTemplateLibraries"},
		{&r.Templates, "code templates", "/codeTemplates"},
		{&r.Alerts, "alerts", "/alerts"},
		{&r.GlobalScripts, "global scripts", "/server/globalScripts"},
		{&r.ConfigMap, "the configuration map", "/server/configurationMap"},
	} {
		b, err := c.do("read "+g.what, http.MethodGet, g.path, "", nil)
		if err != nil {
			return r, err
		}
		*g.dst = b
	}
	return r, nil
}

// saved checks the body of a save call. The engine answers HTTP 200 with
// "false" when it refused the save, so the status alone proves nothing.
func saved(op string, body []byte, err error) error {
	if err != nil {
		return err
	}
	if strings.Contains(string(body), "false") {
		return &Error{Op: op, Status: http.StatusOK, Detail: "the engine refused the save"}
	}
	return nil
}

const xmlType = "application/xml"

// SaveChannel creates or replaces a channel.
func (c *Client) SaveChannel(id string, xml []byte, exists bool) error {
	op := "save channel " + id
	if !exists {
		b, err := c.do(op, http.MethodPost, "/channels", xmlType, xml)
		return saved(op, b, err)
	}
	b, err := c.do(op, http.MethodPut, "/channels/"+url.PathEscape(id)+"?override=true", xmlType, xml)
	return saved(op, b, err)
}

func (c *Client) delete(what, path, id string) error {
	_, err := c.do("delete "+what+" "+id, http.MethodDelete, path+url.PathEscape(id), "", nil)
	return err
}

// DeleteChannel removes a channel.
func (c *Client) DeleteChannel(id string) error { return c.delete("channel", "/channels/", id) }

// DeleteTemplate removes a code template.
func (c *Client) DeleteTemplate(id string) error {
	return c.delete("code template", "/codeTemplates/", id)
}

// DeleteAlert removes an alert.
func (c *Client) DeleteAlert(id string) error { return c.delete("alert", "/alerts/", id) }

// SaveTemplate creates or replaces a code template.
func (c *Client) SaveTemplate(id string, xml []byte) error {
	op := "save code template " + id
	b, err := c.do(op, http.MethodPut, "/codeTemplates/"+url.PathEscape(id)+"?override=true", xmlType, xml)
	return saved(op, b, err)
}

// SaveLibraries replaces the full list of code template libraries.
func (c *Client) SaveLibraries(listXML []byte) error {
	op := "save code template libraries"
	b, err := c.do(op, http.MethodPut, "/codeTemplateLibraries?override=true", xmlType, listXML)
	return saved(op, b, err)
}

// SaveGroups creates or replaces the groups in setXML and removes the groups
// whose ids are in removedXML. Both are <set> documents.
func (c *Client) SaveGroups(setXML, removedXML []byte) error {
	op := "save channel groups"
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, part := range []struct {
		name string
		data []byte
	}{{"channelGroups", setXML}, {"removedChannelGroupIds", removedXML}} {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s.xml"`, part.name, part.name))
		h.Set("Content-Type", xmlType)
		pw, _ := w.CreatePart(h)
		pw.Write(part.data)
	}
	w.Close()
	b, err := c.do(op, http.MethodPost, "/channelgroups/_bulkUpdate?override=true", w.FormDataContentType(), buf.Bytes())
	return saved(op, b, err)
}

// SaveAlert creates or replaces an alert.
func (c *Client) SaveAlert(id string, xml []byte, exists bool) error {
	op := "save alert " + id
	if !exists {
		_, err := c.do(op, http.MethodPost, "/alerts", xmlType, xml)
		return err
	}
	_, err := c.do(op, http.MethodPut, "/alerts/"+url.PathEscape(id), xmlType, xml)
	return err
}

// SaveGlobalScripts replaces the global scripts.
func (c *Client) SaveGlobalScripts(xml []byte) error {
	_, err := c.do("save global scripts", http.MethodPut, "/server/globalScripts", xmlType, xml)
	return err
}

// SaveConfigMap replaces the configuration map.
func (c *Client) SaveConfigMap(xml []byte) error {
	_, err := c.do("save the configuration map", http.MethodPut, "/server/configurationMap", xmlType, xml)
	return err
}

func idSet(ids []string) []byte {
	var b strings.Builder
	b.WriteString("<set>")
	for _, id := range ids {
		b.WriteString("<string>" + id + "</string>")
	}
	b.WriteString("</set>")
	return []byte(b.String())
}

// Deploy deploys the channels and waits for the engine to finish.
func (c *Client) Deploy(ids []string) error {
	_, err := c.do("deploy channels", http.MethodPost, "/channels/_deploy?returnErrors=true", xmlType, idSet(ids))
	return err
}

// Undeploy stops and removes the channels from the running engine.
func (c *Client) Undeploy(ids []string) error {
	_, err := c.do("undeploy channels", http.MethodPost, "/channels/_undeploy?returnErrors=true", xmlType, idSet(ids))
	return err
}

// Statuses returns the dashboard status list, which names deployed channels.
func (c *Client) Statuses() ([]byte, error) {
	return c.do("read channel statuses", http.MethodGet, "/channels/statuses", "", nil)
}
