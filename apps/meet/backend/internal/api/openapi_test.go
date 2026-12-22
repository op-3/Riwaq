package api

import (
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"riwaq/common/session"
)

// The OpenAPI file is written by hand. This holds it to the router: every route is listed with a summary, its path
// parameters and their allowed values, and nothing is listed that the server does not answer.
func TestOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../../../../api/meet.openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			Summary    string
			Tags       []string
			Parameters []struct {
				Name, In string
				Required bool
				Schema   struct{ Enum []string }
			}
			Responses map[string]json.RawMessage
		}
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	listed := map[string]string{}
	for path, ops := range doc.Paths {
		for method, op := range ops {
			key := strings.ToUpper(method) + " " + path
			if strings.TrimSpace(op.Summary) == "" || len(op.Tags) != 1 || len(op.Responses) == 0 {
				t.Errorf("%s: needs a summary, one tag and its responses", key)
			}
			var in []string
			for _, p := range op.Parameters {
				if p.In != "path" {
					continue
				}
				if !p.Required {
					t.Errorf("%s: path parameter %s must be required", key, p.Name)
				}
				in = append(in, p.Name+"="+strings.Join(p.Schema.Enum, "|"))
			}
			slices.Sort(in)
			listed[key] = strings.Join(in, " ")
		}
	}

	served, param := map[string]string{}, regexp.MustCompile(`\{(\w+)(?::([^}]+))?\}`)
	err = chi.Walk((&Server{Sessions: &session.Manager{}, PublicURL: "https://riwaq.example"}).Handler().(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		var in []string
		for _, m := range param.FindAllStringSubmatch(route, -1) {
			in = append(in, m[1]+"="+m[2])
		}
		slices.Sort(in)
		served[method+" "+param.ReplaceAllString(strings.TrimSuffix(route, "/"), "{$1}")] = strings.Join(in, " ")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(served) < 25 {
		t.Fatalf("only %d routes found: the router was not walked", len(served))
	}
	for key, params := range served {
		if got, ok := listed[key]; !ok {
			t.Errorf("%s is served and not in the OpenAPI file", key)
		} else if got != params {
			t.Errorf("%s: the file says parameters %q, the router %q", key, got, params)
		}
	}
	for key := range listed {
		if _, ok := served[key]; !ok {
			t.Errorf("%s is in the OpenAPI file and not served", key)
		}
	}
}
