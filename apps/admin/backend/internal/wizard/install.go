package wizard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"riwaq/admin/internal/agent"
	"riwaq/admin/internal/authz"
	"riwaq/admin/internal/db"
	"riwaq/admin/internal/keycloak"
	"riwaq/admin/internal/mail"
	"riwaq/admin/internal/setup"
	"riwaq/admin/internal/signin"
	"riwaq/common/httpx"
	"riwaq/common/trust"
)

// Progress is the install's record, kept in the database so that a reloaded page or a restarted wizard
// shows where it stands.
type Progress struct {
	Steps     []Step     `json:"steps"`
	Log       []Line     `json:"log"`
	Failure   *Failure   `json:"failure,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
}

type Step struct {
	Name      string     `json:"name"`
	State     string     `json:"state"` // waiting, running, done, failed
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
}

type Line struct {
	At    time.Time `json:"at"`
	Level string    `json:"level"`
	Text  string    `json:"text"`
}

type Failure struct {
	Step   string `json:"step"`
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// work is what a step sees.
type work struct {
	a   Answers
	sec secrets
	// When Install was pressed, in a session opened with the setup code: the administrator's proof of who
	// they are for the changes the wizard makes in their name.
	asked time.Time
	log   func(level, format string, args ...any)
}

type Steps []struct {
	Name string
	Run  func(context.Context, *work) error
}

func (st Steps) empty() Progress {
	p := Progress{Steps: make([]Step, len(st)), Log: []Line{}}
	for i, s := range st {
		p.Steps[i] = Step{Name: s.Name, State: "waiting"}
	}
	return p
}

const maxLines = 2000

// failed is a step's failure in words the page can show. Other errors are shown as "unexpected".
type failed struct{ code, detail string }

func (f *failed) Error() string { return f.code + ": " + f.detail }

func (s *Server) install(w http.ResponseWriter, r *http.Request) error {
	var start Progress
	var a Answers
	var sec secrets
	err := pgx.BeginFunc(r.Context(), s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		st, err := q.LockSetupState(r.Context())
		if err != nil {
			return err
		}
		if st.Phase == "installing" {
			return errBusy
		}
		if a, sec, err = s.load(st); err != nil {
			return err
		}
		if m := missing(a, sec); len(m) > 0 {
			return httpx.E(http.StatusConflict, "setup_incomplete", "Some steps still need an answer: "+strings.Join(m, ", ")+".")
		}
		// Each part is checked again: what was saved may have been valid under other answers.
		_, authorities := a.Authorities.parsed(s.now())
		for _, bad := range []map[string]string{a.Organization.check(), a.Administrator.check(a.Security.Level, true), a.Address.check(), a.Email.check(), a.Security.check(), authorities} {
			if len(bad) > 0 {
				return httpx.Invalid(bad)
			}
		}
		if a.Address.TLS == "own" {
			if c := s.uploaded(a.Address.Hosts()); c == nil || c.Problem != "" {
				// Already moved to the installation by an earlier try is fine: the Agent checks it again.
				if _, err := os.Stat(filepath.Join(s.cfg.Run, "upload", "site.pem")); err == nil || c != nil {
					return httpx.Invalid(map[string]string{"certificate": "needed"})
				}
			}
		}
		// A retry keeps the steps that were done and starts at the one that failed.
		_ = json.Unmarshal(st.Progress, &start)
		if len(start.Steps) != len(s.steps) {
			start = s.steps.empty()
		}
		now := s.now().UTC()
		start.Failure, start.EndedAt = nil, nil
		if start.StartedAt == nil {
			start.StartedAt = &now
		}
		for i := range start.Steps {
			if start.Steps[i].State != "done" {
				start.Steps[i] = Step{Name: start.Steps[i].Name, State: "waiting"}
			}
		}
		raw, _ := json.Marshal(start)
		return q.SaveSetupProgress(r.Context(), db.SaveSetupProgressParams{Phase: "installing", Progress: raw})
	})
	if err != nil {
		return err
	}
	go s.run(context.WithoutCancel(r.Context()), a, sec, start, s.now())
	w.WriteHeader(http.StatusAccepted)
	return nil
}

// run goes through the steps that are not done yet. Each one can be repeated after a failure.
func (s *Server) run(ctx context.Context, a Answers, sec secrets, p Progress, asked time.Time) {
	persist := func(phase string) {
		if len(p.Log) > maxLines {
			p.Log = p.Log[len(p.Log)-maxLines:]
		}
		raw, _ := json.Marshal(p)
		var err error
		if phase == "done" {
			err = s.q.FinishSetup(ctx, raw)
		} else {
			err = s.q.SaveSetupProgress(ctx, db.SaveSetupProgressParams{Phase: phase, Progress: raw})
		}
		if err != nil {
			slog.ErrorContext(ctx, "setup: the progress could not be saved", "error", err)
		}
	}
	wk := &work{a: a, sec: sec, asked: asked}
	wk.log = func(level, format string, args ...any) {
		p.Log = append(p.Log, Line{At: s.now().UTC(), Level: level, Text: fmt.Sprintf(format, args...)})
		persist("installing")
	}
	for i, step := range s.steps {
		if p.Steps[i].State == "done" {
			continue
		}
		now := s.now().UTC()
		p.Steps[i] = Step{Name: step.Name, State: "running", StartedAt: &now}
		persist("installing")
		err := step.Run(ctx, wk)
		end := s.now().UTC()
		p.Steps[i].EndedAt = &end
		if err != nil {
			p.Steps[i].State, p.EndedAt = "failed", &end
			f := &failed{}
			if !errors.As(err, &f) {
				slog.ErrorContext(ctx, "setup: a step failed", "step", step.Name, "error", err)
				f = &failed{"unexpected", "Something went wrong that Riwaq did not expect. The server's log says more."}
			}
			p.Failure = &Failure{Step: step.Name, Code: f.code, Detail: f.detail}
			p.Log = append(p.Log, Line{At: end, Level: "error", Text: f.detail})
			persist("failed")
			return
		}
		p.Steps[i].State = "done"
		persist("installing")
	}
	end := s.now().UTC()
	p.EndedAt = &end
	p.Log = append(p.Log, Line{At: end, Level: "info", Text: "Riwaq is installed"})
	persist("done")
	slog.InfoContext(ctx, "setup: done")
	// Setup closes itself if the page that should ask for it is never shown again.
	go func() {
		time.Sleep(10 * time.Minute)
		if err := s.closeSetup(context.Background()); err != nil {
			slog.Error("setup: closing setup failed", "error", err)
		}
	}()
}

// Interrupted marks an install that was running when the wizard stopped as failed, so that it can be retried.
func (s *Server) Interrupted(ctx context.Context) error {
	st, err := s.q.SetupState(ctx)
	if err != nil || st.Phase != "installing" {
		return err
	}
	var p Progress
	_ = json.Unmarshal(st.Progress, &p)
	for i := range p.Steps {
		if p.Steps[i].State == "running" {
			p.Steps[i].State = "failed"
			p.Failure = &Failure{Step: p.Steps[i].Name, Code: "interrupted", Detail: "Setup stopped while this step was running. Try again to continue."}
		}
	}
	if p.Failure == nil {
		p.Failure = &Failure{Code: "interrupted", Detail: "Setup stopped during the install. Try again to continue."}
	}
	raw, _ := json.Marshal(p)
	return s.q.SaveSetupProgress(ctx, db.SaveSetupProgressParams{Phase: "failed", Progress: raw})
}

var wizardActor = agent.Actor{ID: "setup", Name: "Riwaq setup"}

// operation starts an Agent operation and follows it to its end, copying its log.
func (s *Server) operation(ctx context.Context, wk *work, kind string, params map[string]string) error {
	if s.agent == nil {
		return &failed{"agent_absent", "Riwaq Agent is not connected to setup."}
	}
	o, err := s.agent.Start(ctx, kind, params, uuid.New(), wizardActor)
	if err != nil {
		var he *httpx.Error
		if errors.As(err, &he) {
			return &failed{he.Code, he.Detail}
		}
		return err
	}
	seen := 0
	deadline := s.now().Add(30 * time.Minute)
	for {
		for ; seen < len(o.Log); seen++ {
			wk.log(o.Log[seen].Level, "%s", o.Log[seen].Text)
		}
		switch o.State {
		case "done":
			return nil
		case "failed":
			if o.Failure != nil {
				return &failed{"agent_" + o.Failure.Code, o.Failure.Detail}
			}
			return &failed{"agent_failed", "Riwaq Agent could not finish this step."}
		}
		if s.now().After(deadline) {
			return &failed{"timeout", "This step took longer than 30 minutes."}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
		next, err := s.agent.Operation(ctx, o.ID)
		if err != nil {
			continue // The Agent may be restarting; the deadline ends a wait that never ends.
		}
		o = next
	}
}

func preset(level string) (keycloak.Policy, string) {
	p := keycloak.DefaultPolicy
	p.Password.MinLength = minLength(level)
	if level == "government" {
		return p, "everyone"
	}
	return p, "administrators"
}

func (s *Server) realSteps() Steps {
	return Steps{
		{"authorities", func(ctx context.Context, wk *work) error {
			list, _ := wk.a.Authorities.parsed(s.now())
			if len(list) == 0 {
				wk.log("info", "No certificate authority of the organization was given; the public ones are trusted")
				return nil
			}
			// Left where the Agent picks them up; it checks them again before trusting them.
			dir := filepath.Join(s.cfg.Run, "upload", "trust")
			if err := os.MkdirAll(dir, 0o770); err != nil {
				return err
			}
			var set []string
			for _, x := range list {
				if err := os.WriteFile(filepath.Join(dir, x.Fingerprint+".pem"), x.PEM, 0o640); err != nil {
					return err
				}
				set = append(set, x.Fingerprint)
				wk.log("info", "Trusting %s", x.Subject)
			}
			return s.operation(ctx, wk, "trust.update", map[string]string{"set": strings.Join(set, ",")})
		}},
		{"configure", func(ctx context.Context, wk *work) error {
			ad := wk.a.Address
			params := map[string]string{"layout": ad.Layout, "tls": ad.TLS, "lang": wk.a.Lang}
			if params["lang"] == "" {
				params["lang"] = "en"
			}
			if ad.Layout == "single-domain" {
				params["site"] = ad.Site
			} else {
				params["adminHost"], params["ssoHost"], params["portalHost"] = ad.AdminHost, ad.SSOHost, ad.PortalHost
			}
			if ad.TLS == "auto" {
				// The certificate authority writes to this address about the certificate, nothing else.
				params["email"] = wk.a.Administrator.Email
			}
			wk.log("info", "Writing the settings and starting the database, the session store and the sign-in service")
			return s.operation(ctx, wk, "install.configure", params)
		}},
		{"signin", func(ctx context.Context, wk *work) error {
			adminURL, _, ssoPath := wk.a.Address.URLs()
			base := s.cfg.KeycloakURL + ssoPath
			wk.log("info", "Setting up the sign-in service")
			kc, err := keycloak.Bootstrap(ctx, base, s.cfg.BootstrapID, s.cfg.BootstrapKey)
			if err != nil {
				return &failed{"signin_unreachable", "The sign-in service did not accept setup's request. It may still be starting; try again in a minute."}
			}
			lang := wk.a.Lang
			if lang == "" {
				lang = "en"
			}
			apps := []keycloak.App{{ClientID: "riwaq-admin", Secret: s.cfg.ClientSecret, BaseURL: adminURL, InternalURL: s.cfg.AdminInternal}}
			if s.cfg.PortalSecret != "" {
				apps = append(apps, keycloak.App{ClientID: "riwaq-portal", Secret: s.cfg.PortalSecret, BaseURL: wk.a.Address.PortalURL(), InternalURL: s.cfg.PortalInternal})
			}
			if err := kc.Provision(ctx, keycloak.Config{ServiceClientID: "riwaq-service", ServiceSecret: s.cfg.ServiceSecret, DefaultLang: lang, LoginTheme: "riwaq", Apps: apps}); err != nil {
				return err
			}
			policy, _ := preset(wk.a.Security.Level)
			if err := keycloak.New(base, "riwaq-service", s.cfg.ServiceSecret).SetPolicy(ctx, policy); err != nil {
				return err
			}
			wk.log("info", "The sign-in service is set up, with %d-character passwords", policy.Password.MinLength)
			return nil
		}},
		{"organization", func(ctx context.Context, wk *work) error {
			_, _, ssoPath := wk.a.Address.URLs()
			kc := keycloak.New(s.cfg.KeycloakURL+ssoPath, "riwaq-service", s.cfg.ServiceSecret)
			o, ad := wk.a.Organization, wk.a.Administrator
			lang := wk.a.Lang
			if lang == "" {
				lang = "en"
			}
			wk.log("info", "Creating the organization and its first administrator")
			err := setup.Run(ctx, s.pool, kc, setup.Input{OrganizationEn: o.NameEn, OrganizationAr: o.NameAr, Domain: wk.a.Address.Hosts()[0], Lang: lang, TimeZone: o.TimeZone,
				FirstName: ad.FirstName, LastName: ad.LastName, Email: ad.Email, Password: wk.sec.AdminPassword})
			switch {
			case errors.Is(err, setup.ErrDone):
				// An earlier try got this far. The owner is the one this wizard created, or setup must not go on.
				if _, gerr := s.q.GetUser(ctx, setup.OwnerID(ad.Email)); gerr != nil {
					return &failed{"has_owner", "This installation already has another super administrator."}
				}
			case keycloak.IsStatus(err, http.StatusBadRequest):
				return &failed{"password_refused", "The sign-in service refused the administrator's password. Choose another one in the Administrator step."}
			case err != nil:
				return err
			}
			actor, err := authz.Load(ctx, s.q, authz.Actor{ID: setup.OwnerID(ad.Email), Name: ad.FirstName + " " + ad.LastName, AuthTime: wk.asked})
			if err != nil {
				return err
			}
			// The administrator chose these in the wizard; they are recorded in the change history as theirs.
			policy, who := preset(wk.a.Security.Level)
			if _, err := signin.New(s.pool, kc, func() {}).Save(ctx, actor, signin.Settings{Policy: policy, TwoStepFor: who}); err != nil {
				return err
			}
			wk.log("info", "Two steps at sign-in are asked of %s", map[string]string{"everyone": "everyone", "administrators": "administrators"}[who])
			if e := wk.a.Email; e != nil && !e.Skip {
				pw := wk.sec.MailPassword
				if _, err := mail.New(s.pool, s.box, kc).Save(ctx, actor, mail.Input{Config: mail.Config{Host: e.Host, Port: e.Port, Security: e.Security, Username: e.Username,
					FromAddress: e.FromAddress, FromName: e.FromName}, Password: &pw}); err != nil {
					return err
				}
				wk.log("info", "Email is sent through %s", e.Host)
			}
			return nil
		}},
		{"start", func(ctx context.Context, wk *work) error {
			wk.log("info", "Starting Riwaq Admin and the web server with the final addresses")
			if err := s.operation(ctx, wk, "install.finish", nil); err != nil {
				return err
			}
			client := &http.Client{Timeout: 3 * time.Second}
			for range 120 {
				res, err := client.Get(s.cfg.AdminInternal + "/readyz")
				if err == nil {
					res.Body.Close()
					if res.StatusCode == http.StatusOK {
						wk.log("info", "Riwaq Admin answers")
						return nil
					}
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(time.Second):
				}
			}
			return &failed{"admin_not_ready", "Riwaq Admin started but does not answer. Its log says why."}
		}},
		// The products that were chosen: the Agent installs them from the release, as the Application Center does.
		{"apps", func(ctx context.Context, wk *work) error {
			apps := wk.a.Apps
			if apps == nil || !apps.Drive && !apps.Meet {
				wk.log("info", "No app was chosen. Apps can be installed later from the Application Center.")
				return nil
			}
			install := func(name string, params map[string]string) error {
				wk.log("info", "Installing %s", name)
				params["backup"] = "no" // there is nothing to back up yet
				for k, v := range params {
					if v == "" {
						delete(params, k)
					}
				}
				return s.operation(ctx, wk, "app.install", params)
			}
			if apps.Drive {
				if err := install("Riwaq Drive", map[string]string{"app": "drive", "host": apps.DriveHost}); err != nil {
					return err
				}
			}
			if apps.Meet {
				m := wk.a.Meetings
				return install("Riwaq Meet", map[string]string{"app": "meet", "host": apps.MeetHost, "mediaIP": m.MediaAddress, "with": m.with()})
			}
			return nil
		}},
	}
}

func (s *Server) cleanup(w http.ResponseWriter, r *http.Request) error {
	st := r.Context().Value(ctxKey{}).(db.SetupState)
	if st.Phase != "done" {
		return httpx.E(http.StatusConflict, "setup_not_done", "Setup is not done yet.")
	}
	if err := s.closeSetup(r.Context()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusAccepted)
	return nil
}

// closeSetup asks the Agent to remove the wizard, its addresses and the setup code. This process ends with it.
func (s *Server) closeSetup(ctx context.Context) error {
	if s.agent == nil {
		return &failed{"agent_absent", "Riwaq Agent is not connected to setup."}
	}
	_, err := s.agent.Start(ctx, "install.cleanup", nil, uuid.NewSHA1(uuid.NameSpaceURL, []byte("riwaq:setup:cleanup")), wizardActor)
	return err
}

// Requirements are what the installer measured before it started setup, and whether the Agent answers now.
type Requirements struct {
	Measured  bool       `json:"measured"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	OS        string     `json:"os,omitempty"`
	Supported bool       `json:"supported"`
	Arch      string     `json:"arch,omitempty"`
	CPUs      int        `json:"cpus,omitempty"`
	Memory    int64      `json:"memoryBytes,omitempty"`
	Disk      int64      `json:"diskFreeBytes,omitempty"`
	Ports     []Port     `json:"ports"`
	Docker    string     `json:"docker,omitempty"`
	Minimum   Minimum    `json:"minimum"`
	Agent     string     `json:"agent"` // connected, unreachable or absent
}

type Port struct {
	Port int  `json:"port"`
	Free bool `json:"free"`
}

type Minimum struct {
	CPUs   int   `json:"cpus"`
	Memory int64 `json:"memoryBytes"`
	Disk   int64 `json:"diskBytes"`
}

func (s *Server) requirements(ctx context.Context) Requirements {
	out := Requirements{Ports: []Port{}, Minimum: Minimum{CPUs: 2, Memory: 4 << 30, Disk: 20 << 30}, Agent: "absent"}
	if raw, err := os.ReadFile(filepath.Join(s.cfg.Run, "requirements.json")); err == nil {
		var r Requirements
		if json.Unmarshal(raw, &r) == nil {
			r.Minimum, r.Agent, r.Measured = out.Minimum, out.Agent, true
			if r.Ports == nil {
				r.Ports = []Port{}
			}
			out = r
		}
	}
	if s.agent != nil {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if _, err := s.agent.Status(c); err == nil {
			out.Agent = "connected"
		} else {
			out.Agent = "unreachable"
		}
	}
	return out
}

// Reach is what the address check found for one name.
type Reach struct {
	Host      string   `json:"host"`
	State     string   `json:"state"` // here, elsewhere, unknown
	Addresses []string `json:"addresses"`
}

func (s *Server) checkAddress(w http.ResponseWriter, r *http.Request) error {
	var in Address
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if bad := in.check(); len(bad) > 0 {
		delete(bad, "tls")
		if len(bad) > 0 {
			return httpx.Invalid(bad)
		}
	}
	out := []Reach{}
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, h := range in.Hosts() {
		c := Reach{Host: h, State: "unknown", Addresses: []string{}}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		addrs, err := net.DefaultResolver.LookupHost(ctx, h)
		cancel()
		if err == nil {
			c.Addresses, c.State = addrs, "elsewhere"
			nonce := make([]byte, 16)
			_, _ = rand.Read(nonce)
			n := hex.EncodeToString(nonce)
			if res, err := client.Get("http://" + h + "/.well-known/riwaq-setup/" + n); err == nil {
				body, _ := io.ReadAll(io.LimitReader(res.Body, 200))
				res.Body.Close()
				if res.StatusCode == http.StatusOK && string(body) == s.proof(n) {
					c.State = "here"
				}
			}
		}
		out = append(out, c)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"hosts": out})
	return nil
}

func (s *Server) checkEmail(w http.ResponseWriter, r *http.Request) error {
	var e Email
	if err := httpx.Decode(w, r, &e); err != nil {
		return err
	}
	st := r.Context().Value(ctxKey{}).(db.SetupState)
	a, sec, err := s.load(st)
	if err != nil {
		return err
	}
	e.Skip = false
	bad := e.check()
	if a.Administrator == nil {
		bad["to"] = "no_administrator"
	}
	pw := e.Password
	if pw == "" && e.Username != "" {
		// The stored password goes only to the server it was given for.
		if a.Email != nil && a.Email.Host == e.Host && a.Email.Port == e.Port && a.Email.Username == e.Username && a.Email.Security == e.Security {
			pw = sec.MailPassword
		} else {
			bad["password"] = "required"
		}
	}
	if len(bad) > 0 {
		return httpx.Invalid(bad)
	}
	// Only to the first administrator, whose address setup already has: the check can't send mail elsewhere.
	if err := mail.TestWith(r.Context(), a.Authorities.roots(s.now()), mail.Config{Host: e.Host, Port: e.Port, Security: e.Security, Username: e.Username, FromAddress: e.FromAddress, FromName: e.FromName}, pw, a.Administrator.Email); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// checkAuthorities shows what a pasted text holds, before it is saved.
func (s *Server) checkAuthorities(w http.ResponseWriter, r *http.Request) error {
	var in Authorities
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	list, err := trust.Parse([]byte(in.PEM), s.now())
	if p, ok := err.(*trust.Problem); ok {
		return httpx.Invalid(map[string]string{"pem": "authority_" + p.Code})
	} else if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": views(list)})
	return nil
}
