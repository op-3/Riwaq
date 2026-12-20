package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Admin's figures are served on the private listener to the right secret only, and never on the public one.
func TestInternalReport(t *testing.T) {
	w := start(t)
	f := w.feed
	f.add("user", noura, `{"id":"`+noura+`","firstName":"Noura","status":"active","lang":"en"}`)
	f.add("group", team, `{"id":"`+team+`","name":"Team","kind":"manual"}`)
	f.add("membership", team, `{"groupId":"`+team+`","members":[{"userId":"`+noura+`"}]}`)
	f.add("app", "drive", `{"id":"drive","state":"on","core":false,"url":"/drive/"}`)
	f.add("access", "drive", `{"appId":"drive","groups":[{"groupId":"`+team+`","allow":true}],"people":[]}`)
	w.read()
	folder := w.send(noura, "POST", "/api/v1/folders", map[string]any{"name": "Notes"}).json()["id"].(string)
	w.upload(noura, folder, "notes.txt", []byte("hello"))
	const secret = "a secret of at least thirty-two characters"
	private := httptest.NewServer(Internal(w.files, secret))
	defer private.Close()
	get := func(base, path, authorization string) (int, []byte) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, base+path, nil)
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, b
	}
	for what, authorization := range map[string]string{"nothing": "", "a wrong secret": "Bearer another secret of thirty-two characters", "the secret alone": secret, "an empty one": "Bearer "} {
		if st, _ := get(private.URL, "/internal/v1/report", authorization); st != 401 {
			t.Errorf("%s: %d", what, st)
		}
	}
	st, b := get(private.URL, "/internal/v1/report", "Bearer "+secret)
	var r struct {
		Files        int64 `json:"files"`
		CurrentBytes int64 `json:"currentBytes"`
	}
	if err := json.Unmarshal(b, &r); st != 200 || err != nil || r.Files != 1 || r.CurrentBytes != 5 {
		t.Fatalf("report: %d %s", st, b)
	}
	if st, _ := get(w.url, "/internal/v1/report", "Bearer "+secret); st != 404 {
		t.Fatalf("the public listener serves the report: %d", st)
	}
	if st, _ := get(private.URL, "/api/v1/items", ""); st != 404 {
		t.Fatalf("the private listener serves the API: %d", st)
	}
}
