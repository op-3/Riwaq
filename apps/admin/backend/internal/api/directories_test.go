package api

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"riwaq/admin/internal/keycloak"
	"riwaq/common/testkit"
)

func ldapEntry(uid, first, last, more string) string {
	return fmt.Sprintf("dn: uid=%s,ou=staff,dc=wahat,dc=example\nobjectClass: inetOrgPerson\nuid: %s\ncn: %s %s\ngivenName: %s\nsn: %s\nuserPassword: pw-%s-long\n%s\n", uid, uid, first, last, first, last, uid, more)
}

// TestDirectories follows people of a real LDAP server through import, sign-in, leaving, returning and disconnecting.
func TestDirectories(t *testing.T) {
	lina := ldapEntry("lina", "Lina", "Qasem", "mail: lina@wahat.example\ntitle: Planner\n")
	port, change := testkit.LDAP(t, "dn: ou=staff,dc=wahat,dc=example\nobjectClass: organizationalUnit\nou: staff\n\n"+lina+
		ldapEntry("omar", "Omar", "Saleh", "mail: omar@wahat.example\n")+
		ldapEntry("noura", "Other", "Person", "mail: noura@wahat.example\n")+ // The address of the administrator.
		ldapEntry("nomail", "No", "Mail", ""))
	ctx, kc, origin, b := installed(t)
	expect := expecting(t)

	in := map[string]any{"name": "Wahat directory", "kind": "ldap", "host": "host.docker.internal", "port": port, "tls": false, "baseDn": "ou=staff,dc=wahat,dc=example",
		"bindDn": "cn=admin,dc=wahat,dc=example", "filter": "", "enabled": true, "syncMinutes": 60, "suspendMissing": true, "useDepartments": true}
	st, code, _ := b.call("POST", "/directories", in)
	expect("no password", 422, "invalid", st, code)
	in["password"] = "wrong"
	st, code, _ = b.call("POST", "/directories/test", in)
	expect("test with a wrong password", 409, "directory_credentials", st, code)
	in["password"] = "dir-test"
	st, code, _ = b.call("POST", "/directories/test", in)
	expect("test", 204, "", st, code)
	st, code, d := b.call("POST", "/directories", in)
	expect("connect", 201, "", st, code)
	if _, shown := d["password"]; shown {
		t.Error("the API returned the password")
	}
	path := "/directories/" + d["id"].(string)

	synced := func() map[string]any {
		t.Helper()
		for range 150 {
			if _, _, v := b.call("GET", path, nil); v["waiting"] == false {
				return v
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatal("the synchronization never ended")
		return nil
	}
	again := func(confirm bool) map[string]any {
		t.Helper()
		st, code, _ := b.call("POST", path+"/sync", map[string]any{"suspendMissing": confirm})
		expect("sync", 204, "", st, code)
		return synced()
	}
	person := func(email string) map[string]any {
		t.Helper()
		_, _, l := b.call("GET", "/people?search="+email, nil)
		items, _ := l["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("%s: %d people, %v", email, len(items), l)
		}
		return items[0].(map[string]any)
	}
	if v := synced(); v["people"] != 2.0 || v["skipped"] != 1.0 || v["lastError"] != "" {
		t.Fatalf("first synchronization: %v", v)
	}
	l := person("lina@wahat.example")
	if l["status"] != "active" || l["firstName"] != "Lina" || l["jobTitle"] != "Planner" || l["source"] != "directory" {
		t.Errorf("Lina: %v", l)
	}
	if n := person("noura@wahat.example"); n["firstName"] != "Noura" || n["source"] != "local" {
		t.Errorf("the directory changed a local account: %v", n)
	}

	// The directory checks the password, and Riwaq knows who it is.
	signsIn := func(email, password string) bool {
		x := newBrowser(t, origin)
		x.signIn(email, password)
		st, code, _ := x.call("GET", "/me", nil)
		return st == 200 || code == "not_admin" // With or without a role in Admin.
	}
	if !signsIn("lina@wahat.example", "pw-lina-long") {
		t.Error("Lina could not sign in with the password of the directory")
	}
	if signsIn("lina@wahat.example", "another") {
		t.Error("a wrong password was accepted")
	}
	id := l["id"].(string)

	// Riwaq knows exactly who signed in, although nothing was written to the account in Keycloak.
	_, _, roles := b.call("GET", "/roles", nil)
	for _, r := range roles["items"].([]any) {
		if r := r.(map[string]any); r["key"] == "auditor" {
			st, code, _ = b.call("POST", "/role-assignments", map[string]any{"roleId": r["id"], "userId": id, "reason": "Test"})
			expect("role for a directory person", 201, "", st, code)
		}
	}
	asLina := newBrowser(t, origin)
	asLina.signIn("lina@wahat.example", "pw-lina-long")
	if st, _, me := asLina.call("GET", "/me", nil); st != 200 || me["id"] != id || me["email"] != "lina@wahat.example" {
		t.Errorf("Lina signed in as %v (%d), want %s", me["id"], st, id)
	}

	// Nobody can give a directory person a second password, whatever else is going on at that moment.
	linas, err := kc.FindByEmail(ctx, "lina@wahat.example")
	if err != nil || linas == nil {
		t.Fatalf("Lina's account: %v", err)
	}
	const second = "a second password 9 for Lina"
	stop, syncing := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(syncing)
		for {
			select {
			case <-stop:
				return
			default:
				b.call("POST", path+"/sync", map[string]any{"suspendMissing": false})
				time.Sleep(50 * time.Millisecond)
			}
		}
	}()
	for i := range 40 {
		if err := kc.SetPassword(ctx, linas.ID, second); err == nil {
			t.Fatalf("try %d: Keycloak stored a second password for a directory person", i)
		}
		if i%10 == 0 {
			st, code, _ = b.call("POST", "/people/"+id+"/password-reset", map[string]any{"how": "next_sign_in"})
			expect("password reset during a synchronization", 409, "password_in_directory", st, code)
			st, code, _ = b.call("POST", "/people/"+id+"/password-reset", map[string]any{"how": "email"})
			expect("password link during a synchronization", 409, "password_in_directory", st, code)
		}
	}
	// The same through the sign-in pages: Keycloak is told to ask for a new password, and can't keep it.
	if err := kc.Ask(ctx, linas.ID, keycloak.AskPassword); err != nil {
		t.Fatal(err)
	}
	x := newBrowser(t, origin)
	if page := x.password("lina@wahat.example", "pw-lina-long"); strings.Contains(page, "password-new") {
		x.submit(page, url.Values{"password-new": {second}, "password-confirm": {second}})
	}
	close(stop)
	<-syncing
	synced()
	if err := kc.Ask(ctx, linas.ID, "", keycloak.AskPassword); err != nil {
		t.Fatal(err)
	}
	if signsIn("lina@wahat.example", second) {
		t.Error("a password that was set in Riwaq works for a directory person")
	}
	if !signsIn("lina@wahat.example", "pw-lina-long") {
		t.Error("the password of the directory stopped working")
	}
	list, err := kc.Credentials(ctx, linas.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.Type == "password" && c.ID != "" {
			t.Errorf("Keycloak holds a password of its own for a directory person: %+v", c)
		}
	}

	// Groups of the directory fill groups in Riwaq.
	st, _, planners := b.call("POST", "/groups", map[string]any{"name": "Planners", "description": "", "kind": "manual"})
	expect("group", 201, "", st, "")
	change("ldapadd", "dn: ou=groups,dc=wahat,dc=example\nobjectClass: organizationalUnit\nou: groups\n\n"+
		"dn: cn=planners,ou=groups,dc=wahat,dc=example\nobjectClass: groupOfUniqueNames\ncn: planners\nuniqueMember: uid=lina,ou=staff,dc=wahat,dc=example\n")
	_, _, everyone := b.call("GET", "/groups?kind=everyone", nil)
	in["groups"] = []any{map[string]any{"dn": "cn=planners,ou=groups,dc=wahat,dc=example", "groupId": everyone["items"].([]any)[0].(map[string]any)["id"]}}
	st, code, _ = b.call("PUT", path, in)
	expect("a group that follows a rule", 422, "invalid", st, code)
	in["groups"] = []any{map[string]any{"dn": "CN=Planners, OU=groups, DC=wahat, DC=example", "groupId": planners["id"]}}
	st, code, _ = b.call("PUT", path, in)
	expect("group mapping", 200, "", st, code)
	members := func() string {
		t.Helper()
		_, _, m := b.call("GET", "/groups/"+planners["id"].(string)+"/members", nil)
		names := []string{}
		for _, p := range m["items"].([]any) {
			names = append(names, p.(map[string]any)["email"].(string))
		}
		slices.Sort(names)
		return strings.Join(names, " ")
	}
	if v := synced(); fmt.Sprint(v["seenGroups"]) != "[cn=planners,ou=groups,dc=wahat,dc=example]" || v["groupsRefused"] != 0.0 {
		t.Errorf("groups after the synchronization: %v %v", v["seenGroups"], v["groupsRefused"])
	}
	if got := members(); got != "lina@wahat.example" {
		t.Errorf("members from the directory: %q", got)
	}
	st, code, _ = b.call("POST", "/groups/"+planners["id"].(string)+"/members", map[string]any{"users": []any{person("noura@wahat.example")["id"]}, "role": "member"})
	expect("a member added by hand", 204, "", st, code)
	change("ldapmodify", "dn: cn=planners,ou=groups,dc=wahat,dc=example\nchangetype: modify\nreplace: uniqueMember\nuniqueMember: uid=omar,ou=staff,dc=wahat,dc=example\n")
	again(false)
	if got := members(); got != "noura@wahat.example omar@wahat.example" {
		t.Errorf("members after a change in the directory: %q", got)
	}

	// A mapping works with the rights of whoever saved the connection last. When that person loses them, the directory
	// no longer fills the group, and it does again once someone who may saves it.
	st, _, huda := b.call("POST", "/people", map[string]any{"email": "huda@wahat.example", "firstName": "Huda", "lastName": "Nasser"})
	expect("a second administrator", 201, "", st, "")
	var super string
	_, _, all := b.call("GET", "/roles", nil)
	for _, r := range all["items"].([]any) {
		if r := r.(map[string]any); r["key"] == "super_admin" {
			super = r["id"].(string)
		}
	}
	st, code, given := b.call("POST", "/role-assignments", map[string]any{"roleId": super, "userId": huda["id"], "reason": "Test"})
	expect("super administrator", 201, "", st, code)
	account(t, ctx, kc, huda["id"].(string), "a long phrase for Huda 7")
	h := newBrowser(t, origin)
	h.signIn("huda@wahat.example", "a long phrase for Huda 7")
	saved := map[string]any{}
	for k, v := range in {
		if k != "password" {
			saved[k] = v
		}
	}
	st, code, _ = h.call("PUT", path, saved)
	expect("saved by the second administrator", 200, "", st, code)
	synced()
	st, code, _ = b.call("DELETE", "/role-assignments/"+given["id"].(string), nil)
	expect("the role is taken away", 204, "", st, code)
	change("ldapmodify", "dn: cn=planners,ou=groups,dc=wahat,dc=example\nchangetype: modify\nadd: uniqueMember\nuniqueMember: uid=lina,ou=staff,dc=wahat,dc=example\n")
	again(false)
	if v := synced(); v["groupsRefused"] != 1.0 {
		t.Errorf("a mapping saved by someone who lost the right: %v refused", v["groupsRefused"])
	}
	if got := members(); got != "noura@wahat.example omar@wahat.example" {
		t.Errorf("the directory filled a group with the rights of someone who lost them: %q", got)
	}
	st, code, _ = b.call("PUT", path, saved)
	expect("saved again by an administrator who may", 200, "", st, code)
	if v := synced(); v["groupsRefused"] != 0.0 {
		t.Errorf("after saving again: %v refused", v["groupsRefused"])
	}
	if got := members(); got != "lina@wahat.example noura@wahat.example omar@wahat.example" {
		t.Errorf("members after saving again: %q", got)
	}
	change("ldapmodify", "dn: cn=planners,ou=groups,dc=wahat,dc=example\nchangetype: modify\ndelete: uniqueMember\nuniqueMember: uid=lina,ou=staff,dc=wahat,dc=example\n")
	again(false)
	if got := members(); got != "noura@wahat.example omar@wahat.example" {
		t.Errorf("members at the end of the group checks: %q", got)
	}
	st, code, _ = b.call("POST", "/people/"+id+"/password-reset", map[string]any{"how": "next_sign_in"})
	expect("password of a directory person", 409, "password_in_directory", st, code)
	st, code, _ = b.call("POST", "/people/"+id+"/suspend", map[string]any{"reason": "Leave"})
	expect("suspend", 204, "", st, code)
	time.Sleep(2 * time.Second)
	if signsIn("lina@wahat.example", "pw-lina-long") {
		t.Error("a suspended person signed in")
	}
	again(false)
	if l = person("lina@wahat.example"); l["status"] != "suspended" {
		t.Errorf("the directory undid a suspension: %v", l["status"])
	}
	st, code, _ = b.call("POST", "/people/"+id+"/reactivate", map[string]any{})
	expect("reactivate", 204, "", st, code)

	// The department is found by its name in either language.
	st, _, dep := b.call("POST", "/departments", map[string]any{"nameEn": "Planning", "nameAr": "التخطيط"})
	expect("department", 201, "", st, "")
	change("ldapmodify", "dn: uid=lina,ou=staff,dc=wahat,dc=example\nchangetype: modify\nadd: ou\nou: التخطيط\n-\nreplace: sn\nsn: Haddad\n")
	again(false)
	if l = person("lina@wahat.example"); l["lastName"] != "Haddad" || l["id"] != id || l["departmentId"] != dep["id"] {
		t.Errorf("after a change of name and department: %v", l)
	}

	// One person leaves and returns.
	change("ldapdelete", "uid=omar,ou=staff,dc=wahat,dc=example\n")
	again(false)
	o := person("omar@wahat.example")
	if o["status"] != "suspended" {
		t.Errorf("someone who left is %v", o["status"])
	}
	st, code, _ = b.call("POST", "/people/"+o["id"].(string)+"/reactivate", map[string]any{})
	expect("reactivate someone who left", 409, "left_directory", st, code)

	// Everybody disappears at once: nothing happens without a confirmation.
	change("ldapadd", ldapEntry("sami", "Sami", "Aziz", "mail: sami@wahat.example\n"))
	again(false)
	change("ldapdelete", "uid=lina,ou=staff,dc=wahat,dc=example\nuid=sami,ou=staff,dc=wahat,dc=example\n")
	if v := again(false); v["missing"] != 2.0 {
		t.Errorf("everybody is gone: %v", v)
	}
	if l = person("lina@wahat.example"); l["status"] != "active" {
		t.Errorf("suspended without a confirmation: %v", l["status"])
	}
	if v := again(true); v["missing"] != 0.0 {
		t.Errorf("after the confirmation: %v", v)
	}
	if l = person("lina@wahat.example"); l["status"] != "suspended" {
		t.Errorf("after the confirmation Lina is %v", l["status"])
	}

	// The stored password never goes to another server.
	delete(in, "password")
	in["host"] = "elsewhere.example"
	for _, c := range [][2]string{{"PUT", path}, {"POST", "/directories/test"}} {
		in["id"] = d["id"]
		if c[0] == "PUT" {
			delete(in, "id")
		}
		st, code, e := b.call(c[0], c[1], in)
		expect("another server", 422, "invalid", st, code)
		if fmt.Sprint(e["fields"]) != "map[password:enter_again]" {
			t.Errorf("%s: %v", c[1], e)
		}
	}

	// People stay when the directory is disconnected, and can be invited.
	st, code, _ = b.call("DELETE", path, nil)
	expect("disconnect", 204, "", st, code)
	if l = person("lina@wahat.example"); l["source"] != "local" || l["id"] != id {
		t.Errorf("after disconnecting: %v", l)
	}
	st, code, _ = b.call("POST", "/people/"+id+"/reactivate", map[string]any{})
	expect("reactivate after disconnecting", 204, "", st, code)
	if l = person("lina@wahat.example"); l["status"] != "invited" {
		t.Errorf("after disconnecting and reactivating: %v", l["status"])
	}
	if signsIn("lina@wahat.example", "pw-lina-long") {
		t.Error("the password of the directory still works")
	}
}
