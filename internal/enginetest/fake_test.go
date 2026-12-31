package enginetest

import (
	"net/http"
	"strings"
	"testing"
)

func TestFakeEdges(t *testing.T) {
	f := New()
	defer f.Close()
	cl := f.Client()
	get := func(method, path, body string, header bool) int {
		req, _ := http.NewRequest(method, f.Server.URL+path, strings.NewReader(body))
		if header {
			req.Header.Set("X-Requested-With", "t")
			req.AddCookie(&http.Cookie{Name: "JSESSIONID", Value: "ok"})
		}
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for want, call := range map[int][4]string{
		404: {"GET", "/api/unknown", "", "h"},
		400: {"GET", "/api/channels", "", ""},
		500: {"PUT", "/api/channels/x", "<channel/>", "h"},
	} {
		if got := get(call[0], call[1], call[2], call[3] != ""); got != want {
			t.Errorf("%s %s: status %d, want %d", call[0], call[1], got, want)
		}
	}
	if got := get("POST", "/api/channels/_deploy", "<broken", true); got != 500 {
		t.Errorf("broken deploy body: %d", got)
	}
	if got := get("POST", "/api/channelgroups/_bulkUpdate", "not multipart", true); got != 400 {
		t.Errorf("bad multipart: %d", got)
	}
	defer func() {
		if recover() == nil {
			t.Error("Edit of a missing item did not panic")
		}
	}()
	f.Edit("channels", "missing", nil)
}
