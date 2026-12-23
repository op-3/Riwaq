package keycloak

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"riwaq/common/testkit"
)

func entry(uid, first, last, more string) string {
	return fmt.Sprintf("dn: uid=%s,ou=staff,dc=wahat,dc=example\nobjectClass: inetOrgPerson\nuid: %s\ncn: %s %s\ngivenName: %s\nsn: %s\nuserPassword: pw-%s\n%s\n", uid, uid, first, last, first, last, uid, more)
}

func TestDirectory(t *testing.T) {
	ctx := context.Background()
	port, change := testkit.LDAP(t, "dn: ou=staff,dc=wahat,dc=example\nobjectClass: organizationalUnit\nou: staff\n\n"+
		entry("lina", "Lina", "Qasem", "mail: Lina@wahat.example\ntitle: Planner\ntelephoneNumber: +966 11 000\n")+
		entry("omar", "Omar", "Saleh", "mail: omar@wahat.example\n")+
		entry("taken", "Not", "Dana", "mail: dana@wahat.example\n"))
	base := testkit.Keycloak(t)
	boot, err := Bootstrap(ctx, base, "boot", "boot-test")
	if err != nil {
		t.Fatal(err)
	}
	if err := boot.Provision(ctx, Config{ServiceClientID: "riwaq-service", ServiceSecret: "svc", DefaultLang: "en"}); err != nil {
		t.Fatal(err)
	}
	kc := New(base, "riwaq-service", "svc")
	dana, err := kc.SyncUser(ctx, Person{RiwaqID: "0190f000-0000-7000-8000-000000000001", Email: "dana@wahat.example", FirstName: "Dana", LastName: "Khoury", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}

	right, wrong := "dir-test", "nope"
	d := Directory{Name: "Wahat directory", Kind: "ldap", Host: "host.docker.internal", Port: port, BaseDN: "ou=staff,dc=wahat,dc=example", BindDN: "cn=admin,dc=wahat,dc=example", Password: &right, Enabled: true}
	reason := func(err error) string {
		var e *ErrDirectory
		if errors.As(err, &e) {
			return e.Reason
		}
		return fmt.Sprint(err)
	}
	if err := kc.TestDirectory(ctx, "", d); err != nil {
		t.Errorf("test: %v", err)
	}
	bad := d
	bad.Password = &wrong
	if r := reason(kc.TestDirectory(ctx, "", bad)); r != "credentials" {
		t.Errorf("wrong password: %s", r)
	}
	bad.Port = 1
	if r := reason(kc.TestDirectory(ctx, "", bad)); r != "unreachable" {
		t.Errorf("wrong port: %s", r)
	}

	id, err := kc.CreateDirectory(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	r, err := kc.SyncDirectory(ctx, id)
	t.Logf("sync: %+v %v", r, err)
	list, err := kc.DirectoryUsers(ctx, id)
	t.Logf("users: %+v %v", list, err)
	if len(list) != 2 {
		t.Fatalf("%d people instead of 2", len(list))
	}
	lina := list[0]
	if lina.Email != "lina@wahat.example" {
		lina = list[1]
	}
	if lina.FirstName != "Lina" || lina.LastName != "Qasem" || lina.Title != "Planner" || lina.Phone != "+966 11 000" || lina.EntryID == "" {
		t.Errorf("fields: %+v", lina)
	}
	var still User
	if _, err := kc.do(ctx, http.MethodGet, realm("/users/"+dana), nil, &still); err != nil || still.FirstName != "Dana" {
		t.Errorf("the directory took over a local account: %+v %v", still, err)
	}

	// Nothing can be written to the account except what Riwaq itself decides: on or off, and the language.
	if err := kc.SetPassword(ctx, lina.ID, "a password set in Riwaq"); err == nil {
		t.Error("a directory account got a second password")
	}
	var raw map[string]any
	if _, err := kc.do(ctx, http.MethodGet, realm("/users/"+lina.ID), nil, &raw); err != nil {
		t.Fatal(err)
	}
	// A Riwaq ID stored on it would not be believed either: see owner in packages/go-common/session.
	raw["lastName"], raw["email"] = "Khoury", "someone.else@wahat.example"
	if _, err := kc.do(ctx, http.MethodPut, realm("/users/"+lina.ID), raw, nil); err == nil {
		t.Error("a directory account was given another name and address")
	}
	if err := kc.SetDirectoryUser(ctx, lina.ID, Person{Lang: "ar", Enabled: false}); err != nil {
		t.Errorf("suspend: %v", err)
	}
	change("ldapmodify", "dn: uid=lina,ou=staff,dc=wahat,dc=example\nchangetype: modify\nreplace: sn\nsn: Haddad\n-\nreplace: mail\nmail: lina.h@wahat.example\n")
	// Only "taken", whose address belongs to somebody already, fails again.
	if r, err = kc.SyncDirectory(ctx, id); err != nil || r.Failed != 1 {
		t.Fatal(r, err)
	}
	if list, err = kc.DirectoryUsers(ctx, id); err != nil {
		t.Fatal(err)
	}
	for _, u := range list {
		if u.ID == lina.ID && (u.Enabled || u.LastName != "Haddad" || u.Email != "lina.h@wahat.example" || u.EntryID != lina.EntryID) {
			t.Errorf("after a change in the directory: %+v", u)
		}
	}
	var c struct{ Config map[string][]string }
	if _, err := kc.do(ctx, http.MethodGet, realm("/components/"+id), nil, &c); err != nil || c.Config["editMode"][0] != "READ_ONLY" {
		t.Errorf("the directory is open for changes: %v %v", c.Config["editMode"], err)
	}

	// The stored password is used when none is given, but never sent to another server.
	d.Password = nil
	if err := kc.TestDirectory(ctx, id, d); err != nil {
		t.Errorf("test with the stored password: %v", err)
	}
	d.Name = "Renamed"
	if err := kc.UpdateDirectory(ctx, id, d); err != nil {
		t.Errorf("update: %v", err)
	}
	if _, err = kc.SyncDirectory(ctx, id); err != nil {
		t.Errorf("sync after an update: %v", err)
	}
	moved := d
	moved.Host = "elsewhere.example"
	t.Logf("test at another server: %v", kc.TestDirectory(ctx, id, moved))
	if err := kc.UpdateDirectory(ctx, id, moved); reason(err) != "enter_again" {
		t.Errorf("the stored password follows the connection to another server: %v", err)
	}

	// Someone leaves.
	change("ldapdelete", "uid=omar,ou=staff,dc=wahat,dc=example\n")
	r, err = kc.SyncDirectory(ctx, id)
	t.Logf("sync after leaving: %+v %v", r, err)
	list, err = kc.DirectoryUsers(ctx, id)
	if err != nil || len(list) != 1 {
		t.Errorf("after someone left: %+v %v", list, err)
	}

	if err := kc.DeleteDirectory(ctx, id); err != nil {
		t.Fatal(err)
	}
	if list, err = kc.DirectoryUsers(ctx, id); err != nil || len(list) != 0 {
		t.Errorf("after disconnecting: %v %v", list, err)
	}
}
