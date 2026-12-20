package main

import "testing"

func TestParseHealth(t *testing.T) {
	got, err := parseHealth(" drive=http://drive:8080/readyz, ")
	if err != nil || len(got) != 1 || got["drive"] != "http://drive:8080/readyz" {
		t.Errorf("a good list: %v %v", got, err)
	}
	for _, bad := range []string{"drive", "=http://drive/readyz", "drive=ftp://drive/readyz", "drive=/readyz", "drive=http://"} {
		if _, err := parseHealth(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
