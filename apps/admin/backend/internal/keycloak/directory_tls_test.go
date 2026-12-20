package keycloak

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"riwaq/common/testkit"
)

func provisioned(t *testing.T, base string) *Client {
	t.Helper()
	ctx := context.Background()
	boot, err := Bootstrap(ctx, base, "boot", "boot-test")
	if err != nil {
		t.Fatal(err)
	}
	if err := boot.Provision(ctx, Config{ServiceClientID: "riwaq-service", ServiceSecret: "svc", DefaultLang: "en"}); err != nil {
		t.Fatal(err)
	}
	return New(base, "riwaq-service", "svc")
}

func why(err error) string {
	var e *ErrDirectory
	if errors.As(err, &e) {
		return e.Reason
	}
	if err == nil {
		return "works"
	}
	return err.Error()
}

// TestDirectoryEncryption checks LDAPS and STARTTLS with a private certificate authority, and that a certificate
// is refused when its authority is unknown or its name is not the name that was asked for.
func TestDirectoryEncryption(t *testing.T) {
	ctx := context.Background()
	net := testkit.Network(t)
	known, unknown := testkit.NewAuthority(t, "Wahat CA"), testkit.NewAuthority(t, "Somebody else")
	ldif := "dn: ou=staff,dc=wahat,dc=example\nobjectClass: organizationalUnit\nou: staff\n\n" + entry("lina", "Lina", "Qasem", "mail: lina@wahat.example\n")

	cert, key := known.Issue(t, "ldap.wahat.example")
	testkit.LDAPIn(t, net, []string{"ldap.wahat.example", "alias.wahat.example"}, known.PEM, cert, key, ldif)
	cert, key = unknown.Issue(t, "rogue.wahat.example")
	testkit.LDAPIn(t, net, []string{"rogue.wahat.example"}, unknown.PEM, cert, key, ldif)
	kc := provisioned(t, testkit.KeycloakIn(t, net, known.PEM))

	password := "dir-test"
	d := Directory{Name: "Wahat", Kind: "ldap", BaseDN: "ou=staff,dc=wahat,dc=example", BindDN: "cn=admin,dc=wahat,dc=example", Password: &password, Enabled: true, TLS: true}
	for _, c := range []struct {
		host     string
		port     int
		startTLS bool
		want     string
	}{
		{"ldap.wahat.example", 636, false, "works"},
		{"ldap.wahat.example", 389, true, "works"},
		{"alias.wahat.example", 636, false, "unreachable"}, // The right server under a name that its certificate does not carry.
		{"alias.wahat.example", 389, true, "unreachable"},
		{"rogue.wahat.example", 636, false, "unreachable"}, // A certificate from an authority that nobody trusted.
		{"rogue.wahat.example", 389, true, "unreachable"},
	} {
		d.Host, d.Port, d.StartTLS = c.host, c.port, c.startTLS
		if got := why(kc.TestDirectory(ctx, "", d)); got != c.want {
			t.Errorf("%s:%d STARTTLS %v: %s, want %s", c.host, c.port, c.startTLS, got, c.want)
		}
		id, err := kc.CreateDirectory(ctx, d)
		if err != nil {
			t.Fatalf("%s:%d: %v", c.host, c.port, err)
		}
		_, _ = kc.SyncDirectory(ctx, id)
		list, err := kc.DirectoryUsers(ctx, id)
		if c.want != "works" {
			err = nil // Keycloak answers a listing that can't reach the directory with an error of its own. Nobody is read either way.
		}
		if n := len(list); err != nil || (n == 1) != (c.want == "works") {
			t.Errorf("%s:%d STARTTLS %v: %d people were read (%v), expected it to be %s", c.host, c.port, c.startTLS, n, err, c.want)
		}
		if err := kc.DeleteDirectory(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
}

// TestActiveDirectory reads a Samba Active Directory domain controller, which speaks the same protocol with the same
// names as Microsoft's. It is not Microsoft's server.
func TestActiveDirectory(t *testing.T) {
	ctx := context.Background()
	net := testkit.Network(t)
	ca := testkit.NewAuthority(t, "Wahat CA")
	cert, key := ca.Issue(t, "dc1.ad.wahat.example")
	samba := testkit.SambaAD(t, net, "dc1.ad.wahat.example", ca.PEM, cert, key)
	kc := provisioned(t, testkit.KeycloakIn(t, net, ca.PEM))

	samba("user", "create", "lina", "Pw-lina-long-1", "--given-name=Lina", "--surname=Qasem", "--mail-address=Lina.Qasem@wahat.example", "--job-title=Planner", "--department=Planning", "--telephone-number=+966 11 000")
	samba("user", "create", "omar", "Pw-omar-long-1", "--given-name=Omar", "--surname=Saleh", "--mail-address=omar@wahat.example")
	samba("user", "create", "gone", "Pw-gone-long-1", "--given-name=Gone", "--surname=Away", "--mail-address=gone@wahat.example")
	samba("user", "disable", "gone")
	samba("user", "create", "nomail", "Pw-nomail-long-1")
	samba("group", "add", "Planners")
	samba("group", "addmembers", "Planners", "lina")

	password, wrong := testkit.SambaPassword, "not this one"
	d := Directory{Name: "Wahat AD", Kind: "ad", Host: "dc1.ad.wahat.example", Port: 636, TLS: true, BaseDN: "CN=Users,DC=ad,DC=wahat,DC=example",
		BindDN: "CN=Administrator,CN=Users,DC=ad,DC=wahat,DC=example", Password: &password, Enabled: true}
	if got := why(kc.TestDirectory(ctx, "", d)); got != "works" {
		t.Fatalf("LDAPS: %s", got)
	}
	bad := d
	bad.Password = &wrong
	if got := why(kc.TestDirectory(ctx, "", bad)); got != "credentials" {
		t.Errorf("wrong password: %s", got)
	}
	startTLS := d
	startTLS.Port, startTLS.StartTLS = 389, true
	if got := why(kc.TestDirectory(ctx, "", startTLS)); got != "works" {
		t.Errorf("STARTTLS: %s", got)
	}
	plain := d
	plain.Port, plain.TLS = 389, false
	t.Logf("without encryption (Active Directory refuses a password on an open connection by default): %s", why(kc.TestDirectory(ctx, "", plain)))

	id, err := kc.CreateDirectory(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	r, err := kc.SyncDirectory(ctx, id)
	t.Logf("sync: %+v %v", r, err)
	list, err := kc.DirectoryUsers(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	emails := []string{}
	var lina DirectoryUser
	for _, u := range list {
		emails = append(emails, u.Email)
		if u.Email == "lina.qasem@wahat.example" {
			lina = u
		}
	}
	slices.Sort(emails)
	// Not the disabled account, not the one without an address, and not the built-in accounts, which have no address either.
	if got := strings.Join(emails, " "); got != "lina.qasem@wahat.example omar@wahat.example" {
		t.Errorf("people: %s", got)
	}
	if lina.FirstName != "Lina" || lina.LastName != "Qasem" || lina.Title != "Planner" || lina.Department != "Planning" || lina.Phone != "+966 11 000" ||
		len(lina.EntryID) != 36 || len(lina.Groups) != 1 || !strings.EqualFold(lina.Groups[0], "CN=Planners,CN=Users,DC=ad,DC=wahat,DC=example") {
		t.Errorf("fields: %+v", lina)
	}
	if err := kc.SetPassword(ctx, lina.ID, "a password set in Riwaq"); err == nil {
		t.Error("an Active Directory account got a second password")
	}
	if err := kc.SetDirectoryUser(ctx, lina.ID, Person{Lang: "ar", Enabled: false}); err != nil {
		t.Errorf("suspend in Riwaq: %v", err)
	}
	// The suspension must hold in Keycloak although the account is still enabled in Active Directory.
	if u, err := kc.FindByEmail(ctx, "lina.qasem@wahat.example"); err != nil || u == nil || u.Enabled {
		t.Errorf("after a suspension in Riwaq the account is still enabled in Keycloak: %+v %v", u, err)
	}
	if err := kc.SetDirectoryUser(ctx, lina.ID, Person{Lang: "ar", Enabled: true}); err != nil {
		t.Errorf("reactivate in Riwaq: %v", err)
	}
	if u, err := kc.FindByEmail(ctx, "lina.qasem@wahat.example"); err != nil || u == nil || !u.Enabled {
		t.Errorf("after reactivation: %+v %v", u, err)
	}

	// Disabled in Active Directory means gone for Riwaq, and back when enabled again, as the same entry.
	samba("user", "disable", "lina")
	samba("user", "enable", "gone")
	samba("group", "addmembers", "Planners", "omar")
	if _, err := kc.SyncDirectory(ctx, id); err != nil {
		t.Fatal(err)
	}
	if list, err = kc.DirectoryUsers(ctx, id); err != nil {
		t.Fatal(err)
	}
	emails = emails[:0]
	for _, u := range list {
		emails = append(emails, u.Email)
		if u.Email == "omar@wahat.example" && len(u.Groups) != 1 {
			t.Errorf("Omar's groups: %v", u.Groups)
		}
	}
	slices.Sort(emails)
	if got := strings.Join(emails, " "); got != "gone@wahat.example omar@wahat.example" {
		t.Errorf("people after disabling and enabling: %s", got)
	}
	samba("user", "enable", "lina")
	if _, err := kc.SyncDirectory(ctx, id); err != nil {
		t.Fatal(err)
	}
	list, _ = kc.DirectoryUsers(ctx, id)
	if !slices.ContainsFunc(list, func(u DirectoryUser) bool { return u.EntryID == lina.EntryID }) {
		t.Errorf("Lina did not return as the same entry: %+v", list)
	}
}
