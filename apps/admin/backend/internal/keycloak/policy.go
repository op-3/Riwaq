package keycloak

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Policy is how people sign in. Keycloak keeps it and enforces it, so nothing can drift apart.
type Policy struct {
	Methods  Methods        `json:"methods"`
	Password PasswordPolicy `json:"password"`
	Sessions SessionPolicy  `json:"sessions"`
	Lockout  LockoutPolicy  `json:"lockout"`
	// ResetByEmail shows "Forgot password?" on the sign-in page.
	ResetByEmail bool `json:"resetByEmail"`
}

type Methods struct {
	OTP           bool `json:"otp"`
	SecurityKey   bool `json:"securityKey"`
	RecoveryCodes bool `json:"recoveryCodes"`
	Passkey       bool `json:"passkey"`
}

type PasswordPolicy struct {
	MinLength   int  `json:"minLength"`
	MaxAgeDays  int  `json:"maxAgeDays"` // 0 is never
	History     int  `json:"history"`    // 0 allows old passwords again
	BlockCommon bool `json:"blockCommon"`
}

type SessionPolicy struct {
	MaxMinutes  int `json:"maxMinutes"`
	IdleMinutes int `json:"idleMinutes"`
}

type LockoutPolicy struct {
	Attempts int `json:"attempts"`
	Minutes  int `json:"minutes"`
}

// CommonPasswords is the list in the Keycloak image. See infrastructure/keycloak/password-blacklists.
const CommonPasswords = "riwaq-common.txt"

var DefaultPolicy = Policy{Methods: Methods{OTP: true, SecurityKey: true, RecoveryCodes: true}, Password: PasswordPolicy{MinLength: 12, History: 5, BlockCommon: true},
	Sessions: SessionPolicy{MaxMinutes: 480, IdleMinutes: 30}, Lockout: LockoutPolicy{Attempts: 5, Minutes: 15}, ResetByEmail: true}

// realmPolicy is the part of the realm that Policy covers.
type realmPolicy struct {
	PasswordPolicy           string `json:"passwordPolicy"`
	SSOSessionIdleTimeout    int    `json:"ssoSessionIdleTimeout"`
	SSOSessionMaxLifespan    int    `json:"ssoSessionMaxLifespan"`
	BruteForceProtected      bool   `json:"bruteForceProtected"`
	PermanentLockout         bool   `json:"permanentLockout"`
	FailureFactor            int    `json:"failureFactor"`
	WaitIncrementSeconds     int    `json:"waitIncrementSeconds"`
	MaxFailureWaitSeconds    int    `json:"maxFailureWaitSeconds"`
	MaxDeltaTimeSeconds      int    `json:"maxDeltaTimeSeconds"`
	MinimumQuickLoginSeconds int    `json:"minimumQuickLoginWaitSeconds"`
	ResetPasswordAllowed     bool   `json:"resetPasswordAllowed"`
	// Keycloak ignores the switch for passkeys, without an error, unless the whole group is sent.
	Passkeys            bool   `json:"webAuthnPolicyPasswordlessPasskeysEnabled"`
	PasskeyName         string `json:"webAuthnPolicyPasswordlessRpEntityName"`
	PasskeyStored       string `json:"webAuthnPolicyPasswordlessResidentKey"`
	PasskeyVerification string `json:"webAuthnPolicyPasswordlessUserVerificationRequirement"`
}

func (p Policy) realm() realmPolicy {
	words := []string{fmt.Sprintf("length(%d)", p.Password.MinLength), "notUsername(undefined)", "notEmail(undefined)"}
	if p.Password.History > 0 {
		words = append(words, fmt.Sprintf("passwordHistory(%d)", p.Password.History))
	}
	if p.Password.MaxAgeDays > 0 {
		words = append(words, fmt.Sprintf("forceExpiredPasswordChange(%d)", p.Password.MaxAgeDays))
	}
	if p.Password.BlockCommon {
		words = append(words, "passwordBlacklist("+CommonPasswords+")")
	}
	// Increment and maximum are equal, so the wait is always the one that Admin shows.
	return realmPolicy{PasswordPolicy: strings.Join(words, " and "), SSOSessionIdleTimeout: p.Sessions.IdleMinutes * 60, SSOSessionMaxLifespan: p.Sessions.MaxMinutes * 60,
		BruteForceProtected: true, FailureFactor: p.Lockout.Attempts, WaitIncrementSeconds: p.Lockout.Minutes * 60, MaxFailureWaitSeconds: p.Lockout.Minutes * 60,
		MaxDeltaTimeSeconds: 43200, MinimumQuickLoginSeconds: 60, ResetPasswordAllowed: p.ResetByEmail, Passkeys: p.Methods.Passkey,
		PasskeyName: "Riwaq", PasskeyStored: "required", PasskeyVerification: "required"}
}

var policyWord = regexp.MustCompile(`(\w+)\(([^)]*)\)`)

type execution map[string]any

const browserFlow = "/authentication/flows/browser/executions"

// The second steps inside Keycloak's own browser flow.
const (
	stepOTP      = "auth-otp-form"
	stepKey      = "webauthn-authenticator"
	stepRecovery = "auth-recovery-authn-code-form"
)

func (c *Client) Policy(ctx context.Context) (p Policy, err error) {
	var r realmPolicy
	if _, err = c.do(ctx, http.MethodGet, realm(""), nil, &r); err != nil {
		return p, err
	}
	for _, m := range policyWord.FindAllStringSubmatch(r.PasswordPolicy, -1) {
		n, _ := strconv.Atoi(m[2])
		switch m[1] {
		case "length":
			p.Password.MinLength = n
		case "passwordHistory":
			p.Password.History = n
		case "forceExpiredPasswordChange":
			p.Password.MaxAgeDays = n
		case "passwordBlacklist":
			p.Password.BlockCommon = true
		}
	}
	p.Sessions = SessionPolicy{r.SSOSessionMaxLifespan / 60, r.SSOSessionIdleTimeout / 60}
	p.Lockout = LockoutPolicy{r.FailureFactor, r.WaitIncrementSeconds / 60}
	p.ResetByEmail, p.Methods.Passkey = r.ResetPasswordAllowed, r.Passkeys
	var steps []execution
	if _, err = c.do(ctx, http.MethodGet, realm(browserFlow), nil, &steps); err != nil {
		return p, err
	}
	for _, s := range steps {
		on := s["requirement"] == "ALTERNATIVE"
		switch s["providerId"] {
		case stepOTP:
			p.Methods.OTP = on
		case stepKey:
			p.Methods.SecurityKey = on
		case stepRecovery:
			p.Methods.RecoveryCodes = on
		}
	}
	return p, nil
}

// ErrPolicy means that Keycloak refused the rules, for example because the password list is missing.
var ErrPolicy = errors.New("keycloak: the policy was refused")

func (c *Client) SetPolicy(ctx context.Context, p Policy) error {
	if _, err := c.do(ctx, http.MethodPut, realm(""), p.realm(), nil); IsStatus(err, http.StatusBadRequest) {
		return errors.Join(ErrPolicy, err)
	} else if err != nil {
		return err
	}
	// The same second steps guard a sign-in through another provider. Those flows appear later during provisioning.
	for _, flow := range []string{"browser", flowSignIn, flowFirst, flowSecond} {
		var steps []execution
		if _, err := c.do(ctx, http.MethodGet, realm(executions(flow)), nil, &steps); IsStatus(err, http.StatusNotFound) && flow != "browser" {
			continue
		} else if err != nil {
			return err
		}
		want, found := map[any]bool{stepOTP: p.Methods.OTP, stepKey: p.Methods.SecurityKey, stepRecovery: p.Methods.RecoveryCodes}, 0
		for _, s := range steps {
			on, ours := want[s["providerId"]]
			if !ours {
				continue
			}
			found++
			requirement := "DISABLED"
			if on {
				requirement = "ALTERNATIVE"
			}
			if s["requirement"] == requirement {
				continue
			}
			s["requirement"] = requirement
			if _, err := c.do(ctx, http.MethodPut, realm(executions(flow)), s, nil); err != nil {
				return err
			}
		}
		// Connected apps that always ask for the second step add the same steps once more each.
		if found < len(want) || found%len(want) != 0 {
			return fmt.Errorf("keycloak: the sign-in flow %q has %d of %d second steps", flow, found, len(want))
		}
	}
	return nil
}

// recoveryAfterOTP makes people save recovery codes right after they set up a code app, when codes are switched on.
func (c *Client) recoveryAfterOTP(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodPut, realm("/authentication/required-actions/CONFIGURE_TOTP/config"), map[string]any{"config": map[string]string{"add-recovery-codes": "true"}}, nil)
	return err
}

// Things that Keycloak asks for at the next sign-in.
const (
	AskOTP           = "CONFIGURE_TOTP"
	AskSecurityKey   = "webauthn-register"
	AskPasskey       = "webauthn-register-passwordless"
	AskRecoveryCodes = "CONFIGURE_RECOVERY_AUTHN_CODES"
	AskPassword      = "UPDATE_PASSWORD"
)

// Ask adds and removes what the person must do at the next sign-in.
func (c *Client) Ask(ctx context.Context, id string, add string, remove ...string) error {
	var u map[string]any
	path := realm("/users/" + url.PathEscape(id))
	if _, err := c.do(ctx, http.MethodGet, path, nil, &u); err != nil {
		return err
	}
	have, _ := u["requiredActions"].([]any)
	next := []string{}
	for _, v := range have {
		s, _ := v.(string)
		keep := s != add
		for _, r := range remove {
			keep = keep && s != r
		}
		if keep {
			next = append(next, s)
		}
	}
	if add != "" {
		next = append(next, add)
	}
	u["requiredActions"] = next
	_, err := c.do(ctx, http.MethodPut, path, u, nil)
	return err
}

// Asked lists what the person must do at the next sign-in.
func (c *Client) Asked(ctx context.Context, id string) ([]string, error) {
	var u User
	_, err := c.do(ctx, http.MethodGet, realm("/users/"+url.PathEscape(id)), nil, &u)
	return u.RequiredActions, err
}

// SendPasswordLink emails a link that works once.
func (c *Client) SendPasswordLink(ctx context.Context, id string, seconds int) error {
	_, err := c.do(ctx, http.MethodPut, realm(fmt.Sprintf("/users/%s/execute-actions-email?lifespan=%d", url.PathEscape(id), seconds)), []string{AskPassword}, nil)
	return err
}

type Credential struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Label   string `json:"userLabel"`
	Created int64  `json:"createdDate"`
	Data    string `json:"credentialData"`
}

func (c *Client) Credentials(ctx context.Context, id string) (out []Credential, err error) {
	_, err = c.do(ctx, http.MethodGet, realm("/users/"+url.PathEscape(id)+"/credentials"), nil, &out)
	return out, err
}

func (c *Client) RemoveCredential(ctx context.Context, id, credential string) error {
	_, err := c.do(ctx, http.MethodDelete, realm("/users/"+url.PathEscape(id)+"/credentials/"+url.PathEscape(credential)), nil, nil)
	return err
}

// Locked reports a pause after too many wrong tries, and how many there were.
func (c *Client) Locked(ctx context.Context, id string) (bool, int, error) {
	var s struct {
		Disabled    bool `json:"disabled"`
		NumFailures int  `json:"numFailures"`
	}
	_, err := c.do(ctx, http.MethodGet, realm("/attack-detection/brute-force/users/"+url.PathEscape(id)), nil, &s)
	return s.Disabled, s.NumFailures, err
}

func (c *Client) Unlock(ctx context.Context, id string) error {
	_, err := c.do(ctx, http.MethodDelete, realm("/attack-detection/brute-force/users/"+url.PathEscape(id)), nil, nil)
	return err
}

// AllSessions collects the open sessions of every app. Keycloak lists them only per app.
func (c *Client) AllSessions(ctx context.Context) ([]Session, error) {
	var apps []struct {
		ID       string `json:"id"`
		ClientID string `json:"clientId"`
	}
	if _, err := c.do(ctx, http.MethodGet, realm("/client-session-stats"), nil, &apps); err != nil {
		return nil, err
	}
	const size = 500
	var out []Session
	at := map[string]int{}
	for _, a := range apps {
		for first := 0; ; first += size {
			var page []Session
			if _, err := c.do(ctx, http.MethodGet, realm(fmt.Sprintf("/clients/%s/user-sessions?first=%d&max=%d", url.PathEscape(a.ID), first, size)), nil, &page); err != nil {
				return nil, err
			}
			for _, s := range page {
				if i, seen := at[s.ID]; seen {
					out[i].Clients[a.ID] = a.ClientID
					continue
				}
				s.Clients = map[string]string{a.ID: a.ClientID}
				at[s.ID], out = len(out), append(out, s)
			}
			if len(page) < size {
				break
			}
		}
	}
	return out, nil
}

// EndSession signs one browser out. Keycloak then calls the back channel of the apps it had open.
func (c *Client) EndSession(ctx context.Context, id string) error {
	_, err := c.do(ctx, http.MethodDelete, realm("/sessions/"+url.PathEscape(id)), nil, nil)
	if IsStatus(err, http.StatusNotFound) {
		return nil // Ended meanwhile.
	}
	return err
}
