package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func get(t *testing.T, token string) *http.Response {
	t.Helper()
	srv := httptest.NewServer(newKitsHandler([]byte(sampleCatalog), ""))
	t.Cleanup(srv.Close)
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/me", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestMeAnswers200ForTheTestToken(t *testing.T) {
	resp := get(t, "test-token")
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"email_address":"fixture@example.com"`) || !strings.Contains(string(body), `"label":"laptop"`) {
		t.Fatalf("body %q", body)
	}
}

func TestMeAnswers401ForAnyOtherToken(t *testing.T) {
	for _, token := range []string{"", "wrong"} {
		if resp := get(t, token); resp.StatusCode != 401 {
			t.Fatalf("token %q: status %d", token, resp.StatusCode)
		}
	}
}

const sampleCatalog = `{"schema":1,"sequence":1,"generated_at":"2026-12-09T14:03:11Z","entries":[]}`

func TestServesTheCatalogAtTheKitsPath(t *testing.T) {
	srv := httptest.NewServer(newKitsHandler([]byte(sampleCatalog), ""))
	t.Cleanup(srv.Close)
	resp, err := http.Get(srv.URL + "/kits/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != sampleCatalog {
		t.Fatalf("status %d body %q", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content type %q", ct)
	}
}

func TestKitsFolderIsServedUnderKitsAndReplacesTheCatalogFile(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "files"), 0o755)
	os.WriteFile(filepath.Join(dir, "catalog.json"), []byte(`{"schema":1,"from":"folder"}`), 0o644)
	os.WriteFile(filepath.Join(dir, "files", "abc.tar.zst"), []byte("kit bytes"), 0o644)
	srv := httptest.NewServer(newKitsHandler([]byte(sampleCatalog), dir))
	defer srv.Close()
	for path, want := range map[string]string{"/kits/catalog.json": `"from":"folder"`, "/kits/files/abc.tar.zst": "kit bytes"} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || !strings.Contains(string(body), want) {
			t.Errorf("%s: %d %q", path, resp.StatusCode, body)
		}
	}
	resp, _ := http.Get(srv.URL + "/kits/files/missing")
	if resp.StatusCode != 404 {
		t.Errorf("missing file: %d", resp.StatusCode)
	}
}

func post(t *testing.T, srv *httptest.Server, token, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/results", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestResultsAnswersClearedWith110XPThenDuplicateForTheSameBytes(t *testing.T) {
	srv := httptest.NewServer(newKitsHandler([]byte(sampleCatalog), ""))
	t.Cleanup(srv.Close)
	body := `{"challenge":"fixture/hello-counter","status":"pass"}`

	code, first := post(t, srv, "test-token", body)
	_, again := post(t, srv, "test-token", body)

	quest, _ := first["quest"].(map[string]any)
	xp, _ := first["xp"].(map[string]any)
	if code != 200 || first["duplicate"] != false || again["duplicate"] != true || quest["state"] != "cleared" || xp["total"] != float64(110) {
		t.Fatalf("code %d first %v again %v", code, first, again)
	}
}

func TestResultsForAFailingRunGivesNoXP(t *testing.T) {
	srv := httptest.NewServer(newKitsHandler([]byte(sampleCatalog), ""))
	t.Cleanup(srv.Close)

	_, out := post(t, srv, "test-token", `{"challenge":"fixture/hello-counter","status":"fail"}`)

	quest, _ := out["quest"].(map[string]any)
	xp, _ := out["xp"].(map[string]any)
	if out["status"] != "fail" || quest["state"] != "in_progress" || xp["total"] != float64(0) {
		t.Fatalf("out %v", out)
	}
}

func TestResultsRejectsAMissingTokenAndAnUnreadableBody(t *testing.T) {
	srv := httptest.NewServer(newKitsHandler([]byte(sampleCatalog), ""))
	t.Cleanup(srv.Close)

	if code, _ := post(t, srv, "", `{}`); code != 401 {
		t.Fatalf("no token: %d", code)
	}
	if code, _ := post(t, srv, "test-token", `not json`); code != 422 {
		t.Fatalf("bad body: %d", code)
	}
}

func TestResultsListsADebriefForEachStageThatPassedForTheFirstTime(t *testing.T) {
	srv := httptest.NewServer(newKitsHandler([]byte(sampleCatalog), ""))
	t.Cleanup(srv.Close)

	_, first := post(t, srv, "test-token", `{"challenge":"fixture/lab","status":"fail","stages":[{"id":"S1","status":"pass"},{"id":"S2","status":"fail"}]}`)
	_, second := post(t, srv, "test-token", `{"challenge":"fixture/lab","status":"partial","stages":[{"id":"S1","status":"pass"},{"id":"S2","status":"pass"}]}`)

	for want, got := range map[string]any{
		`[{"new":true,"stage":"S1","url":"/challenges/fixture/lab/debrief/S1"}]`: first["debriefs"],
		`[{"new":true,"stage":"S2","url":"/challenges/fixture/lab/debrief/S2"}]`: second["debriefs"],
	} {
		if b, _ := json.Marshal(got); string(b) != want {
			t.Errorf("debriefs = %s, want %s", b, want)
		}
	}
}

func postJSON(t *testing.T, url, body string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, out
}

func deviceSite(t *testing.T, mode string) string {
	t.Helper()
	h, err := withDevice(newKitsHandler([]byte(sampleCatalog), ""), mode)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

func pollAnswers(t *testing.T, mode string, n int) []string {
	t.Helper()
	base := deviceSite(t, mode)
	status, code := postJSON(t, base+"/api/v1/device/code", `{"label":"x"}`)
	if status != 200 || code["user_code"] != "TEST-CODE" || code["verification_uri"] != base+"/device" || code["interval"] != float64(1) || code["device_code"] == "" {
		t.Fatalf("code answer: %d %v", status, code)
	}
	var got []string
	for range n {
		status, body := postJSON(t, base+"/api/v1/device/token", `{"device_code":"`+code["device_code"].(string)+`"}`)
		if status == 200 {
			got = append(got, "token:"+body["access_token"].(string))
		} else {
			got = append(got, body["error"].(string))
		}
	}
	return got
}

func TestDeviceModesAnswerPendingThenTheirOutcome(t *testing.T) {
	cases := map[string][]string{
		"ok":     {"authorization_pending", "authorization_pending", "token:test-token"},
		"slow":   {"slow_down", "token:test-token"},
		"deny":   {"access_denied", "access_denied"},
		"expire": {"expired_token", "expired_token"},
	}
	for mode, want := range cases {
		if got := pollAnswers(t, mode, len(want)); !slices.Equal(got, want) {
			t.Fatalf("%s: got %v want %v", mode, got, want)
		}
	}
}

func TestDeviceTokenWithAnUnknownDeviceCodeIsInvalidGrant(t *testing.T) {
	base := deviceSite(t, "ok")
	status, body := postJSON(t, base+"/api/v1/device/token", `{"device_code":"nope"}`)
	if status != 400 || body["error"] != "invalid_grant" {
		t.Fatalf("%d %v", status, body)
	}
}

func TestAnUnknownDeviceModeIsRefused(t *testing.T) {
	if _, err := withDevice(http.NewServeMux(), "bogus"); err == nil {
		t.Fatal("want an error")
	}
}

func TestProgressAnswersTheSampleDocumentForTheTestTokenAnd401ForOthers(t *testing.T) {
	srv := httptest.NewServer(newKitsHandler([]byte(sampleCatalog), ""))
	t.Cleanup(srv.Close)
	for token, want := range map[string]int{"test-token": 200, "wrong": 401, "": 401} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/progress", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			XP struct {
				Total int `json:"total"`
			} `json:"xp"`
			Realms []struct {
				ID string `json:"id"`
			} `json:"realms"`
		}
		json.NewDecoder(resp.Body).Decode(&doc)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("token %q: status %d", token, resp.StatusCode)
		}
		if want == 200 && (doc.XP.Total != 240 || len(doc.Realms) != 1 || doc.Realms[0].ID != "workshop") {
			t.Fatalf("document %+v", doc)
		}
	}
}
