package testkit

import "testing"

func TestSamba(t *testing.T) {
	net := Network(t)
	ca := NewAuthority(t, "Wahat CA")
	cert, key := ca.Issue(t, "dc1.ad.wahat.example")
	tool := SambaAD(t, net, "dc1.ad.wahat.example", ca.PEM, cert, key)
	t.Log(tool("user", "list"))
}
