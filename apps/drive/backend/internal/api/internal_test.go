package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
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
	private := httptest.NewServer(Internal(w.files, secret, "", func() bool { return true }))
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

// Meet keeps recordings in the organizer's space, acting for them with its own secret: the person's access and
// Drive's rules apply, and Admin's secret opens none of it (nor Meet's Admin's report).
func TestMeetKeepsRecordings(t *testing.T) {
	w := start(t)
	f := w.feed
	f.add("user", noura, `{"id":"`+noura+`","firstName":"Noura","status":"active","lang":"en"}`)
	f.add("user", omar, `{"id":"`+omar+`","firstName":"Omar","status":"active","lang":"en"}`)
	const salma = "01900000-0000-7000-8000-000000000003" // in the organization, without Drive
	f.add("user", salma, `{"id":"`+salma+`","firstName":"Salma","status":"active","lang":"en"}`)
	f.add("group", team, `{"id":"`+team+`","name":"Team","kind":"manual"}`)
	f.add("membership", team, `{"groupId":"`+team+`","members":[{"userId":"`+noura+`"},{"userId":"`+omar+`"}]}`)
	f.add("app", "drive", `{"id":"drive","state":"on","core":false,"url":"/drive/"}`)
	f.add("access", "drive", `{"appId":"drive","groups":[{"groupId":"`+team+`","allow":true}],"people":[]}`)
	f.add("organization", "true", `{"nameEn":"Wahat","driveOutsideLinks":true}`)
	w.read()
	const admin, meet = "a secret of at least thirty-two characters", "meet's own secret, thirty-two characters"
	private := httptest.NewServer(Internal(w.files, admin, meet, func() bool { return true }))
	defer private.Close()
	call := func(secret, method, path string, body []byte, headers ...string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, private.URL+path, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		return res.StatusCode, m
	}
	data := []byte("not really a video, but bytes all the same")
	begin := func(owner, name string) (int, map[string]any) {
		b, _ := json.Marshal(map[string]any{"folder": "Meet recordings", "name": name, "size": len(data)})
		return call(meet, "POST", "/internal/v1/meet/uploads?owner="+owner, b)
	}
	if st, _ := call(admin, "POST", "/internal/v1/meet/uploads?owner="+noura, []byte(`{}`)); st != 401 {
		t.Fatalf("Admin's secret: %d", st)
	}
	if st, _ := call(meet, "GET", "/internal/v1/report", nil); st != 401 {
		t.Fatalf("Meet's secret read Admin's report: %d", st)
	}
	if st, _ := call(meet, "POST", "/internal/v1/meet/uploads?owner=nobody", []byte(`{}`)); st != 422 {
		t.Fatalf("no owner: %d", st)
	}
	if st, _ := begin(salma, "r.mp4"); st != 403 {
		t.Fatalf("someone without Drive: %d", st)
	}
	keep := func(name string) map[string]any {
		t.Helper()
		st, u := begin(noura, name)
		if st != 201 {
			t.Fatalf("begin: %d %v", st, u)
		}
		id := u["id"].(string)
		sum := sha256.Sum256(data)
		if st, m := call(meet, "PUT", "/internal/v1/meet/uploads/"+id+"/parts/1?owner="+noura, data,
			"X-Riwaq-Checksum", base64.StdEncoding.EncodeToString(sum[:]), "Content-Type", "application/octet-stream"); st != 204 {
			t.Fatalf("part: %d %v", st, m)
		}
		st, v := call(meet, "POST", "/internal/v1/meet/uploads/"+id+"/complete?owner="+noura, nil)
		if st != 200 {
			t.Fatalf("complete: %d %v", st, v)
		}
		return v
	}
	one, two := keep("Weekly review.mp4"), keep("Weekly review.mp4")
	if one["parentId"] == nil || one["parentId"] != two["parentId"] || two["name"] == one["name"] {
		t.Fatalf("one folder, two names: %v / %v", one, two)
	}
	item := one["id"].(string)
	// It is Noura's, in her own Drive; Omar sees it once Meet shares it with him.
	if a := w.send(noura, "GET", "/api/v1/items/"+item, nil); a.status != 200 || a.json()["owner"].(map[string]any)["id"] != noura {
		t.Fatalf("the owner: %d %s", a.status, a.body)
	}
	if a := w.send(omar, "GET", "/api/v1/items/"+item, nil); a.status != 404 {
		t.Fatalf("before sharing: %d", a.status)
	}
	if st, m := call(meet, "POST", "/internal/v1/meet/items/"+item+"/access?owner="+noura, []byte(`{"viewers":["`+omar+`","`+salma+`"]}`)); st != 200 {
		t.Fatalf("access: %d %v", st, m)
	}
	if a := w.send(omar, "GET", "/api/v1/items/"+item, nil); a.status != 200 || a.json()["role"] != "viewer" {
		t.Fatalf("a viewer: %d %s", a.status, a.body)
	}
	// The organization keeps recordings inside: a link for colleagues is fine, one for people outside is refused. Where
	// Meet says it may go outside, the organization's own policy for links decides.
	outside := map[string]any{"audience": "outside", "download": false}
	if a := w.send(noura, "PUT", "/api/v1/items/"+item+"/link", outside); a.status != 403 || a.json()["code"] != "inside_only" {
		t.Fatalf("a recording kept inside got a link for outside: %d %s", a.status, a.body)
	}
	if a := w.send(noura, "PUT", "/api/v1/items/"+item+"/link", map[string]any{"audience": "organization", "download": false}); a.status != 200 {
		t.Fatalf("a link for colleagues: %d %s", a.status, a.body)
	}
	if st, m := call(meet, "POST", "/internal/v1/meet/items/"+two["id"].(string)+"/access?owner="+noura, []byte(`{"outside":true}`)); st != 200 {
		t.Fatalf("access: %d %v", st, m)
	}
	if a := w.send(noura, "PUT", "/api/v1/items/"+two["id"].(string)+"/link", outside); a.status != 200 {
		t.Fatalf("a recording that may go outside: %d %s", a.status, a.body)
	}
	// Meet can't reach anyone else's files: acting for Omar, Noura's other recording doesn't exist.
	if st, _ := call(meet, "GET", "/internal/v1/meet/items/"+two["id"].(string)+"?owner="+omar, nil); st != 404 {
		t.Fatalf("someone else's: %d", st)
	}
	if st, _ := call(meet, "DELETE", "/internal/v1/meet/items/"+item+"?owner="+noura, nil); st != 204 {
		t.Fatalf("trash: %d", st)
	}
	if st, m := call(meet, "GET", "/internal/v1/meet/items/"+item+"?owner="+noura, nil); st != 200 || m["trashed"] != true {
		t.Fatalf("in the trash: %d %v", st, m)
	}
	// The organizer's space, as Drive counts it: both recordings are in it.
	if st, m := call(meet, "GET", "/internal/v1/meet/storage?owner="+noura, nil); st != 200 || m["used"].(float64) < 2 || m["organizationFull"] != false {
		t.Fatalf("storage: %d %v", st, m)
	}
	// Without a secret of its own, Meet gets nothing.
	closed := httptest.NewServer(Internal(w.files, admin, "", func() bool { return true }))
	defer closed.Close()
	req, _ := http.NewRequest("GET", closed.URL+"/internal/v1/meet/items/"+item+"?owner="+noura, nil)
	req.Header.Set("Authorization", "Bearer ")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 401 {
		t.Fatalf("no secret set: %v %v", err, res)
	}
}
