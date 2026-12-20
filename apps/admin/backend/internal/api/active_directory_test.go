package api

import (
	"fmt"
	"testing"
	"time"

	"riwaq/common/testkit"
)

// TestActiveDirectory follows people of a Samba Active Directory domain controller through Riwaq: an encrypted
// connection with a private certificate authority, import, sign-in with the domain password, groups, departments,
// and an account that is disabled in the domain. Samba speaks Active Directory's protocol. It is not Microsoft's server.
func TestActiveDirectory(t *testing.T) {
	net := testkit.Network(t)
	ca := testkit.NewAuthority(t, "Wahat CA")
	cert, key := ca.Issue(t, "dc1.ad.wahat.example")
	samba := testkit.SambaAD(t, net, "dc1.ad.wahat.example", ca.PEM, cert, key)
	samba("user", "create", "lina", "Pw-lina-long-1", "--given-name=Lina", "--surname=Qasem", "--mail-address=Lina.Qasem@wahat.example", "--job-title=Planner", "--department=Planning")
	samba("user", "create", "omar", "Pw-omar-long-1", "--given-name=Omar", "--surname=Saleh", "--mail-address=omar@wahat.example")
	samba("group", "add", "Planners")
	samba("group", "addmembers", "Planners", "lina")

	ctx, kc, origin, b := installedOn(t, testkit.KeycloakIn(t, net, ca.PEM))
	expect := expecting(t)
	st, _, dep := b.call("POST", "/departments", map[string]any{"nameEn": "Planning", "nameAr": "التخطيط"})
	expect("department", 201, "", st, "")
	st, _, planners := b.call("POST", "/groups", map[string]any{"name": "Planners", "description": "", "kind": "manual"})
	expect("group", 201, "", st, "")

	in := map[string]any{"name": "Wahat AD", "kind": "ad", "host": "dc1.ad.wahat.example", "port": 389, "tls": false, "startTls": false, "baseDn": "CN=Users,DC=ad,DC=wahat,DC=example",
		"bindDn": "CN=Administrator,CN=Users,DC=ad,DC=wahat,DC=example", "password": testkit.SambaPassword, "filter": "", "enabled": true, "syncMinutes": 60, "suspendMissing": true, "useDepartments": true,
		"groups": []any{map[string]any{"dn": "cn=planners,cn=users,dc=ad,dc=wahat,dc=example", "groupId": planners["id"]}}}
	st, code, _ := b.call("POST", "/directories/test", in)
	expect("a password on an open connection", 409, "directory_credentials", st, code)
	in["tls"], in["startTls"] = true, true
	st, code, _ = b.call("POST", "/directories/test", in)
	expect("STARTTLS", 204, "", st, code)
	in["port"], in["startTls"] = 636, false
	st, code, d := b.call("POST", "/directories", in)
	expect("connect with LDAPS", 201, "", st, code)
	path := "/directories/" + d["id"].(string)

	synced := func() map[string]any {
		t.Helper()
		for range 200 {
			if _, _, v := b.call("GET", path, nil); v["waiting"] == false {
				return v
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatal("the synchronization never ended")
		return nil
	}
	again := func() map[string]any {
		t.Helper()
		st, code, _ := b.call("POST", path+"/sync", map[string]any{"suspendMissing": false})
		expect("sync", 204, "", st, code)
		return synced()
	}
	person := func(email string) map[string]any {
		t.Helper()
		_, _, l := b.call("GET", "/people?search="+email, nil)
		items, _ := l["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("%s: %d people", email, len(items))
		}
		return items[0].(map[string]any)
	}
	members := func() string {
		t.Helper()
		_, _, m := b.call("GET", "/groups/"+planners["id"].(string)+"/members", nil)
		out := ""
		for _, p := range m["items"].([]any) {
			out += p.(map[string]any)["email"].(string) + " "
		}
		return out
	}
	signsIn := func(email, password string) (bool, any) {
		x := newBrowser(t, origin)
		x.signIn(email, password)
		st, code, me := x.call("GET", "/me", nil)
		return st == 200 || code == "not_admin", me["id"]
	}

	if v := synced(); v["people"] != 2.0 || v["lastError"] != "" || v["groupsRefused"] != 0.0 {
		t.Fatalf("first synchronization: %v", v)
	}
	l := person("lina.qasem@wahat.example")
	if l["firstName"] != "Lina" || l["lastName"] != "Qasem" || l["jobTitle"] != "Planner" || l["departmentId"] != dep["id"] || l["source"] != "directory" || l["status"] != "active" {
		t.Errorf("Lina: %v", l)
	}
	if got := members(); got != "lina.qasem@wahat.example " {
		t.Errorf("members from the domain group: %q", got)
	}
	id := l["id"].(string)

	// The domain checks the password, and Riwaq knows who it is.
	_, _, roles := b.call("GET", "/roles", nil)
	for _, r := range roles["items"].([]any) {
		if r := r.(map[string]any); r["key"] == "auditor" {
			b.call("POST", "/role-assignments", map[string]any{"roleId": r["id"], "userId": id, "reason": "Test"})
		}
	}
	if ok, me := signsIn("lina.qasem@wahat.example", "Pw-lina-long-1"); !ok || me != id {
		t.Errorf("sign-in with the domain password: %v, as %v, want %s", ok, me, id)
	}
	if ok, _ := signsIn("lina.qasem@wahat.example", "Pw-lina-long-2"); ok {
		t.Error("a wrong password was accepted")
	}
	account, err := kc.FindByEmail(ctx, "lina.qasem@wahat.example")
	if err != nil || account == nil {
		t.Fatalf("Lina's account: %v", err)
	}
	if err := kc.SetPassword(ctx, account.ID, "a second password 9 for Lina"); err == nil {
		t.Error("Keycloak stored a second password for a domain account")
	}
	if ok, _ := signsIn("lina.qasem@wahat.example", "a second password 9 for Lina"); ok {
		t.Error("a password that was set in Riwaq works for a domain account")
	}
	st, code, _ = b.call("POST", "/people/"+id+"/password-reset", map[string]any{"how": "next_sign_in"})
	expect("password reset", 409, "password_in_directory", st, code)

	// Wrong tries count against a domain account as against any other, and an administrator can clear them.
	_, _, state := b.call("GET", "/people/"+id+"/sign-in", nil)
	t.Logf("after two wrong tries: locked=%v", state["locked"])
	st, code, _ = b.call("POST", "/people/"+id+"/unlock", map[string]any{})
	expect("unlock", 204, "", st, code)

	// A password that is changed in the domain is the one that works, and the old one stops working.
	samba("user", "setpassword", "lina", "--newpassword=Pw-lina-long-3")
	if ok, _ := signsIn("lina.qasem@wahat.example", "Pw-lina-long-3"); !ok {
		t.Error("the new domain password does not work")
	}
	if ok, _ := signsIn("lina.qasem@wahat.example", "Pw-lina-long-1"); ok {
		t.Error("the old domain password still works")
	}
	b.call("POST", "/people/"+id+"/unlock", map[string]any{})

	// Suspended in Riwaq: the domain password no longer gets in, and the next synchronization does not undo it.
	st, code, _ = b.call("POST", "/people/"+id+"/suspend", map[string]any{"reason": "Leave"})
	expect("suspend", 204, "", st, code)
	time.Sleep(2 * time.Second)
	if ok, _ := signsIn("lina.qasem@wahat.example", "Pw-lina-long-3"); ok {
		t.Error("a person suspended in Riwaq signed in")
	}
	again()
	if l = person("lina.qasem@wahat.example"); l["status"] != "suspended" {
		t.Errorf("the domain undid a suspension: %v", l["status"])
	}
	st, code, _ = b.call("POST", "/people/"+id+"/reactivate", map[string]any{})
	expect("reactivate", 204, "", st, code)
	time.Sleep(2 * time.Second)
	if ok, _ := signsIn("lina.qasem@wahat.example", "Pw-lina-long-3"); !ok {
		t.Error("a reactivated person can't sign in")
	}

	// Disabled in the domain: suspended in Riwaq. Enabled again: back, as the same person. Groups follow.
	samba("user", "disable", "lina")
	// Before Riwaq has heard of it, the domain itself refuses the password.
	if ok, _ := signsIn("lina.qasem@wahat.example", "Pw-lina-long-3"); ok {
		t.Error("an account that was just disabled in the domain signed in")
	}
	samba("group", "addmembers", "Planners", "omar")
	again()
	if l = person("lina.qasem@wahat.example"); l["status"] != "suspended" || l["id"] != id {
		t.Errorf("disabled in the domain: %v", l["status"])
	}
	if ok, _ := signsIn("lina.qasem@wahat.example", "Pw-lina-long-3"); ok {
		t.Error("an account that is disabled in the domain signed in")
	}
	st, code, _ = b.call("POST", "/people/"+id+"/reactivate", map[string]any{})
	expect("reactivate someone the domain disabled", 409, "left_directory", st, code)
	samba("user", "enable", "lina")
	samba("group", "removemembers", "Planners", "lina")
	again()
	if l = person("lina.qasem@wahat.example"); l["status"] != "active" || l["id"] != id {
		t.Errorf("enabled again: %v %v", l["status"], l["id"])
	}
	if got := members(); got != "omar@wahat.example " {
		t.Errorf("members after changes in the domain: %q", got)
	}
	b.call("POST", "/people/"+id+"/unlock", map[string]any{}) // the refused tries above count as wrong tries
	if ok, me := signsIn("lina.qasem@wahat.example", "Pw-lina-long-3"); !ok || me != id {
		t.Errorf("after returning: %v as %v", ok, me)
	}
	if v := synced(); fmt.Sprint(v["lastError"]) != "" {
		t.Errorf("last error: %v", v["lastError"])
	}
}
