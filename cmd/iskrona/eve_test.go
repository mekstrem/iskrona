package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

func TestDeriveFeesUsesSkillsAndNPCStandings(t *testing.T) {
	station := eveStation{OwnerID: 1, FactionID: 2}
	skills := eveSkills{Skills: []eveSkill{{SkillID: accountingID, CurrentLevel: 5}, {SkillID: brokerSkillID, CurrentLevel: 5}}}
	standings := []eveStanding{{FromID: 1, FromType: "npc_corp", Standing: 10}, {FromID: 2, FromType: "faction", Standing: 10}}
	broker, tax, accounting, brokerRelations := deriveFees(skills, standings, station)
	if math.Abs(broker-.01) > 1e-9 || math.Abs(tax-.03375) > 1e-9 || accounting != 5 || brokerRelations != 5 {
		t.Fatalf("derived = %.5f/%.5f/%d/%d", broker, tax, accounting, brokerRelations)
	}
}

func TestDeriveFeesDefaultsForMissingSkills(t *testing.T) {
	broker, tax, _, _ := deriveFees(eveSkills{}, nil, eveStation{})
	if broker != .03 || tax != .075 {
		t.Fatalf("derived = %.3f/%.3f, want .030/.075", broker, tax)
	}
}

const (
	expertStationName = "Jita IV - Moon 11 - Expert Housing Production Plant"
	arnonStationName  = "Arnon IX - Moon 3 - Sisters of EVE Bureau"
)

func TestResolveStationCaldariOwners(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		want        eveStation
	}{
		{"default Jita 4-4", "", eveStation{ID: jita44ID, Name: jita44Name, OwnerID: 1000035, FactionID: 500001}},
		{"Expert Housing by ID", "60003055", eveStation{ID: 60003055, Name: expertStationName, OwnerID: 1000027, FactionID: 500001}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &eveClient{httpClient: &http.Client{Transport: roundTripper(func(r *http.Request) *http.Response {
				if r.Method != http.MethodGet || r.Header.Get("Authorization") != "" {
					t.Fatalf("station and owner lookups should be public GETs, got %s %s", r.Method, r.URL)
				}
				switch r.URL.String() {
				case fmt.Sprintf("https://esi.evetech.net/latest/universe/stations/%d/", tc.want.ID):
					return jsonResponse(http.StatusOK, fmt.Sprintf(`{"name":%q,"owner":%d,"race_id":1,"system_id":30000142}`, tc.want.Name, tc.want.OwnerID))
				case fmt.Sprintf("https://sde.evetech.net/tranquility/latest/npcCorporations/%d.json", tc.want.OwnerID):
					return jsonResponse(http.StatusOK, `{"factionID":500001,"raceID":1}`)
				default:
					t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
					return nil
				}
			})}}
			station, err := c.resolveStation(t.Context(), tc.input)
			if err != nil || station != tc.want {
				t.Fatalf("station = %#v, error = %v; want %#v", station, err, tc.want)
			}
		})
	}
}

func TestResolveStationUsesOwnerStandingsForBrokerFee(t *testing.T) {
	c := &eveClient{httpClient: &http.Client{Transport: roundTripper(func(r *http.Request) *http.Response {
		switch r.URL.String() {
		case "https://esi.evetech.net/latest/universe/ids/":
			body, err := io.ReadAll(r.Body)
			if r.Method != http.MethodPost || err != nil || string(body) != `["`+arnonStationName+`"]` {
				t.Fatalf("station name lookup: %s, body %s, error %v", r.Method, body, err)
			}
			return jsonResponse(http.StatusOK, `{"stations":[{"id":60012607,"name":"`+arnonStationName+`"}]}`)
		case "https://esi.evetech.net/latest/universe/stations/60012607/":
			return jsonResponse(http.StatusOK, `{"name":"`+arnonStationName+`","owner":1000130,"race_id":1,"system_id":30005001}`)
		case "https://sde.evetech.net/tranquility/latest/npcCorporations/1000130.json":
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "" {
				t.Fatalf("corporation lookup should be a public GET, got %s %s", r.Method, r.URL)
			}
			return jsonResponse(http.StatusOK, `{"factionID":500016,"raceID":8,"name":{"en":"Sisters of EVE"}}`)
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
			return nil
		}
	})}}
	want := eveStation{ID: 60012607, Name: arnonStationName, OwnerID: 1000130, FactionID: 500016}
	station, err := c.resolveStation(t.Context(), arnonStationName)
	if err != nil || station != want {
		t.Fatalf("station = %#v, error = %v; want %#v", station, err, want)
	}
	standings := []eveStanding{
		{FromID: 500001, FromType: "faction", Standing: 1},
		{FromID: 500016, FromType: "faction", Standing: 8},
		{FromID: 1000130, FromType: "npc_corp", Standing: 5},
	}
	broker, _, _, _ := deriveFees(eveSkills{}, standings, station)
	if math.Abs(broker-.0266) > 1e-9 {
		t.Fatalf("broker fee = %.5f, want .02660 using Sisters faction and owner standings", broker)
	}
}

func TestResolveStationOwnerFactionErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"missing faction", http.StatusOK, `{"raceID":1}`, "has no NPC faction"},
		{"zero faction", http.StatusOK, `{"factionID":0}`, "has no NPC faction"},
		{"negative faction", http.StatusOK, `{"factionID":-1}`, "has no NPC faction"},
		{"not an NPC owner", http.StatusNotFound, `{}`, "404 test"},
		{"request failure", http.StatusServiceUnavailable, `{}`, "503 test"},
		{"malformed data", http.StatusOK, `{"factionID":`, "unexpected EOF"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &eveClient{httpClient: &http.Client{Transport: roundTripper(func(r *http.Request) *http.Response {
				switch r.URL.String() {
				case "https://esi.evetech.net/latest/universe/stations/60012607/":
					return jsonResponse(http.StatusOK, `{"name":"`+arnonStationName+`","owner":1000130,"race_id":1}`)
				case "https://sde.evetech.net/tranquility/latest/npcCorporations/1000130.json":
					return jsonResponse(tc.status, tc.body)
				default:
					t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
					return nil
				}
			})}}
			station, err := c.resolveStation(t.Context(), "60012607")
			if station != (eveStation{}) || err == nil {
				t.Fatalf("station = %#v, error = %v; want a failed resolution", station, err)
			}
			for _, text := range []string{"60012607", "1000130", "CCP SDE", "set fees manually", tc.want} {
				if !strings.Contains(err.Error(), text) {
					t.Errorf("error = %v, want %q", err, text)
				}
			}
		})
	}
}

func TestResolveStationRejectsUnsupportedLocation(t *testing.T) {
	c := &eveClient{httpClient: &http.Client{Transport: roundTripper(func(r *http.Request) *http.Response { return jsonResponse(http.StatusOK, `{"name":"Structure"}`) })}}
	old := eveAPIBase
	eveAPIBase = "https://esi.test/latest"
	defer func() { eveAPIBase = old }()
	_, err := c.resolveStation(context.Background(), "60000001")
	if err == nil || !strings.Contains(err.Error(), "not a supported NPC station") {
		t.Fatalf("error = %v", err)
	}
}

func TestAuthorizeUsesLocalCallbackAndPKCE(t *testing.T) {
	oldID, oldToken, oldAuthorize := eveClientID, eveSSOToken, eveSSOAuthorize
	defer func() { eveClientID, eveSSOToken, eveSSOAuthorize = oldID, oldToken, oldAuthorize }()
	eveClientID = "test-client"
	tokenServer := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code_verifier") == "" || r.Form.Get("client_id") != "test-client" {
			t.Fatalf("form = %v", r.Form)
		}
		payload := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"CHARACTER:EVE:123","name":"Mikko"}`))
		fmt.Fprintf(w, `{"access_token":"x.%s.y","refresh_token":"refresh"}`, payload)
	})}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go tokenServer.Serve(ln)
	defer tokenServer.Close()
	eveSSOToken = "http://" + ln.Addr().String() + "/token"
	c := &eveClient{httpClient: http.DefaultClient, loginTimeout: time.Second, openBrowser: func(raw string) error {
		u, err := url.Parse(raw)
		if err != nil {
			return err
		}
		if u.Query().Get("code_challenge_method") != "S256" {
			t.Fatal("missing PKCE method")
		}
		callback := eveCallbackURL + "?code=code&state=" + url.QueryEscape(u.Query().Get("state"))
		resp, err := http.Get(callback)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}}
	token, character, err := c.authorize(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if token.RefreshToken != "refresh" || character.ID != 123 || character.Name != "Mikko" {
		t.Fatalf("got %#v %#v", token, character)
	}
}

func TestCallbackRejectsMismatchedState(t *testing.T) {
	stopCallback, result, err := startCallbackServer("expected")
	if err != nil {
		t.Skipf("localhost callback port unavailable: %v", err)
	}
	defer stopCallback()
	resp, err := http.Get(eveCallbackURL + "?code=x&state=wrong")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	select {
	case got := <-result:
		t.Fatalf("invalid state produced result: %+v", got)
	default:
	}
	resp, err = http.Get(eveCallbackURL + "?code=valid&state=expected")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid callback status = %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(body), "EVE authorization received. Return to the terminal for the final result. You can close this page.\n"; got != want {
		t.Fatalf("valid callback body = %q, want %q", got, want)
	}
	select {
	case got := <-result:
		if got.code != "valid" || got.err != nil {
			t.Fatalf("result = %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("valid callback produced no result")
	}
}

func TestCallbackReportsValidStateErrors(t *testing.T) {
	for _, tc := range []struct{ query, message string }{
		{"error=access_denied", "EVE login failed: access_denied"},
		{"", "EVE login callback has no authorization code"},
	} {
		t.Run(tc.message, func(t *testing.T) {
			stopCallback, result, err := startCallbackServer("expected")
			if err != nil {
				t.Skipf("localhost callback port unavailable: %v", err)
			}
			defer stopCallback()
			resp, err := http.Get(eveCallbackURL + "?state=expected&" + tc.query)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			select {
			case got := <-result:
				if got.err == nil || got.err.Error() != tc.message {
					t.Fatalf("result = %+v", got)
				}
			case <-time.After(time.Second):
				t.Fatal("callback produced no result")
			}
		})
	}
}

func TestCallbackCleanupReleasesPort(t *testing.T) {
	stopCallback, _, err := startCallbackServer("state")
	if err != nil {
		t.Fatal(err)
	}
	if err := stopCallback(); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "localhost:8765")
	if err != nil {
		t.Fatalf("rebind callback port immediately after cleanup: %v", err)
	}
	defer ln.Close()
}

func TestCallbackReportsPortInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "localhost:8765")
	if err != nil {
		t.Skipf("localhost callback port unavailable: %v", err)
	}
	defer ln.Close()
	_, _, err = startCallbackServer("state")
	if err == nil {
		t.Fatal("startCallbackServer succeeded while port is occupied")
	}
}

func TestLoginTokenRefreshesSavedAuthorization(t *testing.T) {
	oldID, oldToken := eveClientID, eveSSOToken
	defer func() { eveClientID, eveSSOToken = oldID, oldToken }()
	eveClientID = "test-client"
	eveSSOToken = "https://sso.test/token"
	c := &eveClient{store: memoryCredentialStore{"iskrona/eve-refresh-token-42": "old"}, httpClient: &http.Client{Transport: roundTripper(func(r *http.Request) *http.Response {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "old" || r.Form.Get("client_id") != "test-client" {
			t.Fatalf("form = %v", r.Form)
		}
		return jsonResponse(http.StatusOK, `{"access_token":"new-access","refresh_token":"new-refresh"}`)
	})}, openBrowser: func(string) error { t.Fatal("browser should not open for a saved authorization"); return nil }}
	token, character, err := c.loginToken(context.Background(), Config{EVE: EVEConfig{CharacterID: 42, CharacterName: "Mikko"}})
	if err != nil {
		t.Fatal(err)
	}
	if token.RefreshToken != "new-refresh" || character.ID != 42 {
		t.Fatalf("got %#v %#v", token, character)
	}
}

func TestLoginTokenFallbackAndErrors(t *testing.T) {
	browserErr := errors.New("browser invoked")
	storeErr := errors.New("store unavailable")
	networkErr := errors.New("network unavailable")
	tests := []struct {
		name         string
		characterID  int64
		getErr       error
		status       int
		body         string
		transportErr error
		cancel       bool
		want         error
		context      string
	}{
		{name: "no character", want: browserErr},
		{name: "missing credential", characterID: 42, getErr: fmt.Errorf("wrapped: %w", keyring.ErrNotFound), want: browserErr},
		{name: "revoked", characterID: 42, status: 400, body: `{"error":"invalid_grant"}`, want: browserErr},
		{name: "store failure", characterID: 42, getErr: storeErr, want: storeErr, context: "credential store"},
		{name: "network failure", characterID: 42, transportErr: networkErr, want: networkErr, context: "refresh EVE authorization"},
		{name: "canceled refresh", characterID: 42, transportErr: context.Canceled, want: context.Canceled, context: "refresh EVE authorization"},
		{name: "canceled before browser", cancel: true, want: context.Canceled, context: "authorize EVE login"},
		{name: "unauthorized not revoked", characterID: 42, status: 401, body: `{"error":"invalid_grant"}`, context: "401 test"},
		{name: "server failure not revoked", characterID: 42, status: 500, body: `{"error":"invalid_grant"}`, context: "500 test"},
		{name: "other oauth error", characterID: 42, status: 400, body: `{"error":"invalid_client"}`, context: "400 test"},
		{name: "malformed error", characterID: 42, status: 400, body: `{`, context: "400 test"},
		{name: "malformed success", characterID: 42, status: 200, body: `{`, context: "decode response"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.cancel {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			c := &eveClient{
				store: &recordingCredentialStore{values: map[string]string{"iskrona/eve-refresh-token-42": "old"}, getErr: tc.getErr},
				httpClient: &http.Client{Transport: errorRoundTripper(func(*http.Request) (*http.Response, error) {
					if tc.transportErr != nil {
						return nil, tc.transportErr
					}
					return jsonResponse(tc.status, tc.body), nil
				})},
				openBrowser: func(string) error { return browserErr },
			}
			_, _, err := c.loginToken(ctx, Config{EVE: EVEConfig{CharacterID: tc.characterID}})
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) || (tc.context != "" && !strings.Contains(err.Error(), tc.context)) || (tc.want == nil && errors.Is(err, browserErr)) {
				t.Fatalf("loginToken error = %v, want %v containing %q", err, tc.want, tc.context)
			}
		})
	}
}

func TestLoginPersistsDerivedFeesAuthorizationAndOutput(t *testing.T) {
	configPath := useIsolatedUserConfigDir(t)
	initial := DefaultConfig()
	initial.Market.MaxJumps = 7
	initial.Fees.BuyBroker = .012
	initial.EVE = EVEConfig{CharacterID: 42, CharacterName: "Old name"}
	if err := SaveConfig(configPath, initial); err != nil {
		t.Fatal(err)
	}

	oldAPI, oldToken := eveAPIBase, eveSSOToken
	defer func() { eveAPIBase, eveSSOToken = oldAPI, oldToken }()
	eveAPIBase, eveSSOToken = "https://esi.test/latest", "https://sso.test/token"
	store := memoryCredentialStore{"iskrona/eve-refresh-token-42": "old-refresh"}
	c := &eveClient{store: store, httpClient: &http.Client{Transport: roundTripper(func(r *http.Request) *http.Response {
		switch r.URL.String() {
		case "https://esi.test/latest/universe/stations/60003760/":
			return jsonResponse(http.StatusOK, `{"name":"Jita IV - Moon 4 - Caldari Navy Assembly Plant","owner":1000035,"race_id":1}`)
		case "https://sde.evetech.net/tranquility/latest/npcCorporations/1000035.json":
			return jsonResponse(http.StatusOK, `{"factionID":500001}`)
		case "https://sso.test/token":
			return jsonResponse(http.StatusOK, `{"access_token":"access","refresh_token":"new-refresh"}`)
		case "https://esi.test/latest/characters/42/skills/":
			if r.Header.Get("Authorization") != "Bearer access" {
				t.Fatalf("skills authorization = %q", r.Header.Get("Authorization"))
			}
			return jsonResponse(http.StatusOK, `{"skills":[{"skill_id":16622,"current_skill_level":5},{"skill_id":3446,"current_skill_level":5}]}`)
		case "https://esi.test/latest/characters/42/standings/":
			if err := saveMaxJumps(configPath, 13); err != nil {
				t.Fatal(err)
			}
			if err := saveTheme(configPath, "amarr"); err != nil {
				t.Fatal(err)
			}
			return jsonResponse(http.StatusOK, `[{"from_id":1000035,"from_type":"npc_corp","standing":10},{"from_id":500001,"from_type":"faction","standing":10}]`)
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
			return nil
		}
	})}, openBrowser: func(string) error { t.Fatal("browser should not open"); return nil }}

	var out strings.Builder
	if err := c.login(context.Background(), &out, ""); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if got.EVE.CharacterID != 42 || got.EVE.CharacterName != "Old name" || got.EVE.StationID != jita44ID || got.EVE.StationName != jita44Name {
		t.Fatalf("saved EVE config = %#v", got.EVE)
	}
	if got.Fees.BuyBroker != .012 || math.Abs(got.Fees.Broker-.01) > 1e-9 || math.Abs(got.Fees.SalesTax-.03375) > 1e-9 {
		t.Fatalf("saved fees = %#v", got.Fees)
	}
	if got.Market.MaxJumps != 13 || got.Display.Theme != "amarr" {
		t.Fatalf("unrelated config changed: %#v", got.Market)
	}
	if store["iskrona/eve-refresh-token-42"] != "new-refresh" {
		t.Fatalf("saved refresh token = %q", store["iskrona/eve-refresh-token-42"])
	}
	for _, want := range []string{"EVE fees updated", "Character: Old name", "Station: " + jita44Name, "Accounting: 5", "Broker Relations: 5", "Broker fee: 1.000%", "Sales tax: 3.375%"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q:\n%s", want, out.String())
		}
	}
}

func TestLoginDoesNotPersistConfigWhenCredentialSaveFails(t *testing.T) {
	configPath := useIsolatedUserConfigDir(t)
	initial := DefaultConfig()
	initial.EVE = EVEConfig{CharacterID: 42, CharacterName: "Mikko"}
	if err := SaveConfig(configPath, initial); err != nil {
		t.Fatal(err)
	}
	oldAPI, oldToken := eveAPIBase, eveSSOToken
	defer func() { eveAPIBase, eveSSOToken = oldAPI, oldToken }()
	eveAPIBase, eveSSOToken = "https://esi.test/latest", "https://sso.test/token"
	storeErr := errors.New("credential store unavailable")
	store := &recordingCredentialStore{values: map[string]string{"iskrona/eve-refresh-token-42": "old-refresh"}, setErr: storeErr}
	c := &eveClient{store: store, httpClient: &http.Client{Transport: roundTripper(func(r *http.Request) *http.Response {
		switch r.URL.Path {
		case "/latest/universe/stations/60003760/":
			return jsonResponse(http.StatusOK, `{"name":"Jita IV - Moon 4 - Caldari Navy Assembly Plant","owner":1000035,"race_id":1}`)
		case "/tranquility/latest/npcCorporations/1000035.json":
			return jsonResponse(http.StatusOK, `{"factionID":500001}`)
		case "/token":
			return jsonResponse(http.StatusOK, `{"access_token":"access","refresh_token":"new-refresh"}`)
		case "/latest/characters/42/skills/":
			return jsonResponse(http.StatusOK, `{"skills":[]}`)
		case "/latest/characters/42/standings/":
			return jsonResponse(http.StatusOK, `[]`)
		default:
			t.Fatalf("unexpected request path %q", r.URL.Path)
			return nil
		}
	})}}
	if err := c.login(context.Background(), io.Discard, ""); err == nil || !strings.Contains(err.Error(), storeErr.Error()) {
		t.Fatalf("login error = %v", err)
	}
	got, err := LoadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if got != initial {
		t.Fatalf("config changed after credential failure: got %#v, want %#v", got, initial)
	}
}

type failConfigSaveStore struct {
	credentialStore
	path string
	t    *testing.T
}

func (s failConfigSaveStore) Set(service, user, value string) error {
	if value == "new-refresh" {
		if err := os.Rename(s.path, s.path+".backup"); err != nil {
			s.t.Fatal(err)
		}
		if err := os.Mkdir(s.path, 0700); err != nil {
			s.t.Fatal(err)
		}
	}
	return s.credentialStore.Set(service, user, value)
}

func TestFirstLoginConfigSaveFailureLeavesNoCredentialAfterLogout(t *testing.T) {
	path := useIsolatedUserConfigDir(t)
	initial := DefaultConfig()
	if err := SaveConfig(path, initial); err != nil {
		t.Fatal(err)
	}
	oldAPI, oldToken := eveAPIBase, eveSSOToken
	defer func() { eveAPIBase, eveSSOToken = oldAPI, oldToken }()
	eveAPIBase, eveSSOToken = "https://esi.test/latest", "https://sso.test/token"
	store := &recordingCredentialStore{}
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"CHARACTER:EVE:42","name":"Mikko"}`))
	c := &eveClient{store: failConfigSaveStore{credentialStore: store, path: path, t: t}, loginTimeout: time.Second, openBrowser: func(raw string) error {
		u, err := url.Parse(raw)
		if err != nil {
			return err
		}
		resp, err := http.Get(eveCallbackURL + "?code=code&state=" + url.QueryEscape(u.Query().Get("state")))
		if err == nil {
			resp.Body.Close()
		}
		return err
	}, httpClient: &http.Client{Transport: roundTripper(func(r *http.Request) *http.Response {
		switch r.URL.Path {
		case "/latest/universe/stations/60003760/":
			return jsonResponse(http.StatusOK, `{"name":"Jita IV - Moon 4 - Caldari Navy Assembly Plant","owner":1000035,"race_id":1}`)
		case "/tranquility/latest/npcCorporations/1000035.json":
			return jsonResponse(http.StatusOK, `{"factionID":500001}`)
		case "/token":
			return jsonResponse(http.StatusOK, fmt.Sprintf(`{"access_token":"x.%s.y","refresh_token":"new-refresh"}`, payload))
		case "/latest/characters/42/skills/":
			return jsonResponse(http.StatusOK, `{"skills":[]}`)
		case "/latest/characters/42/standings/":
			return jsonResponse(http.StatusOK, `[]`)
		default:
			t.Fatalf("unexpected request: %s", r.URL)
			return nil
		}
	})}}
	if err := c.login(context.Background(), io.Discard, ""); err == nil || !strings.Contains(err.Error(), "replace config") {
		t.Fatalf("login error = %v", err)
	}
	key := "iskrona/eve-refresh-token-42"
	if len(store.deleted) != 1 || store.deleted[0] != key {
		t.Fatalf("rollback deletions = %v", store.deleted)
	}
	if _, ok := store.values[key]; ok {
		t.Fatal("new credential remains after failed login")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".backup", path); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(path)
	if err != nil || got != initial {
		t.Fatalf("config = %#v, error = %v", got, err)
	}
	if err := c.logout(io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(store.deleted) != 1 {
		t.Fatalf("logout unexpectedly deleted a credential: %v", store.deleted)
	}
	if _, ok := store.values[key]; ok {
		t.Fatal("credential remains after logout")
	}
}

func TestLoginConfigSaveFailureRollsBackAuthorization(t *testing.T) {
	for _, tc := range []struct {
		name        string
		missing     bool
		getErr      error
		rollbackErr error
	}{
		{name: "restore existing"},
		{name: "remove new", missing: true},
		{name: "read failure", getErr: errors.New("read denied")},
		{name: "restore failure", rollbackErr: errors.New("restore denied")},
		{name: "delete failure", missing: true, rollbackErr: errors.New("delete denied")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := useIsolatedUserConfigDir(t)
			initial := DefaultConfig()
			initial.EVE = EVEConfig{CharacterID: 42, CharacterName: "Mikko"}
			if err := SaveConfig(path, initial); err != nil {
				t.Fatal(err)
			}
			oldAPI, oldToken := eveAPIBase, eveSSOToken
			defer func() { eveAPIBase, eveSSOToken = oldAPI, oldToken }()
			eveAPIBase, eveSSOToken = "https://esi.test/latest", "https://sso.test/token"
			store := &rollbackTestStore{memoryCredentialStore: memoryCredentialStore{"iskrona/eve-refresh-token-42": "old-refresh"}, missing: tc.missing, getErr: tc.getErr, rollbackErr: tc.rollbackErr}
			var credentials credentialStore = store
			if tc.getErr == nil {
				credentials = failConfigSaveStore{credentialStore: store, path: path, t: t}
			}
			c := &eveClient{store: credentials, httpClient: &http.Client{Transport: roundTripper(func(r *http.Request) *http.Response {
				switch r.URL.Path {
				case "/latest/universe/stations/60003760/":
					return jsonResponse(http.StatusOK, `{"name":"Jita IV - Moon 4 - Caldari Navy Assembly Plant","owner":1000035,"race_id":1}`)
				case "/tranquility/latest/npcCorporations/1000035.json":
					return jsonResponse(http.StatusOK, `{"factionID":500001}`)
				case "/token":
					return jsonResponse(http.StatusOK, `{"access_token":"access","refresh_token":"new-refresh"}`)
				case "/latest/characters/42/skills/":
					return jsonResponse(http.StatusOK, `{"skills":[]}`)
				case "/latest/characters/42/standings/":
					return jsonResponse(http.StatusOK, `[]`)
				default:
					t.Fatalf("unexpected request: %s", r.URL)
					return nil
				}
			})}}
			err := c.login(context.Background(), io.Discard, "")
			if err == nil {
				t.Fatal("login succeeded")
			}
			if tc.getErr != nil {
				if !errors.Is(err, tc.getErr) {
					t.Fatalf("login error = %v", err)
				}
			} else {
				if !strings.Contains(err.Error(), "replace config") {
					t.Fatalf("login error = %v", err)
				}
				if tc.rollbackErr != nil && !errors.Is(err, tc.rollbackErr) {
					t.Fatalf("rollback error missing: %v", err)
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path+".backup", path); err != nil {
					t.Fatal(err)
				}
			}
			got, err := LoadConfig(path)
			if err != nil || got != initial {
				t.Fatalf("config = %#v, error = %v", got, err)
			}
			value, exists := store.memoryCredentialStore["iskrona/eve-refresh-token-42"]
			if tc.rollbackErr != nil {
				if !exists || value != "new-refresh" {
					t.Fatalf("credential = %q, exists = %v", value, exists)
				}
			} else if tc.missing {
				if exists {
					t.Fatalf("new credential remains: %q", value)
				}
			} else if !exists || value != "old-refresh" {
				t.Fatalf("credential = %q, exists = %v", value, exists)
			}
			store.rollbackErr = nil
			if err := c.logout(io.Discard); err != nil {
				t.Fatal(err)
			}
			if _, exists := store.memoryCredentialStore["iskrona/eve-refresh-token-42"]; exists {
				t.Fatal("credential remains after logout")
			}
			got, err = LoadConfig(path)
			if err != nil || got.EVE != (EVEConfig{}) {
				t.Fatalf("config after logout = %#v, error = %v", got, err)
			}
		})
	}
}

type rollbackTestStore struct {
	memoryCredentialStore
	gets                int
	missing             bool
	getErr, rollbackErr error
}

func (s *rollbackTestStore) Get(service, user string) (string, error) {
	s.gets++
	if s.gets == 2 {
		if s.getErr != nil {
			return "", s.getErr
		}
		if s.missing {
			delete(s.memoryCredentialStore, service+"/"+user)
			return "", keyring.ErrNotFound
		}
	}
	return s.memoryCredentialStore.Get(service, user)
}

func (s *rollbackTestStore) Set(service, user, value string) error {
	if value == "old-refresh" && s.rollbackErr != nil {
		return s.rollbackErr
	}
	return s.memoryCredentialStore.Set(service, user, value)
}

func (s *rollbackTestStore) Delete(service, user string) error {
	if s.rollbackErr != nil {
		return s.rollbackErr
	}
	return s.memoryCredentialStore.Delete(service, user)
}

func TestLogoutDeletesCredentialAndClearsOnlyEVEMetadata(t *testing.T) {
	configPath := useIsolatedUserConfigDir(t)
	want := DefaultConfig()
	want.Market.MaxJumps = 9
	want.Fees = FeeConfig{Broker: .025, SalesTax: .035}
	want.EVE = EVEConfig{CharacterID: 42, CharacterName: "Mikko", StationID: jita44ID, StationName: jita44Name}
	if err := SaveConfig(configPath, want); err != nil {
		t.Fatal(err)
	}
	store := &recordingCredentialStore{values: map[string]string{"iskrona/eve-refresh-token-42": "refresh"}}
	c := &eveClient{store: store}
	var out strings.Builder
	if err := c.logout(&out); err != nil {
		t.Fatal(err)
	}
	if len(store.deleted) != 1 || store.deleted[0] != "iskrona/eve-refresh-token-42" {
		t.Fatalf("deleted credentials = %#v", store.deleted)
	}
	got, err := LoadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	want.EVE = EVEConfig{}
	if got != want {
		t.Fatalf("config after logout = %#v, want %#v", got, want)
	}
	if out.String() != "EVE authorization removed\n" {
		t.Fatalf("logout output = %q", out.String())
	}
}

func TestLogoutCredentialFailurePreservesConfig(t *testing.T) {
	configPath := useIsolatedUserConfigDir(t)
	want := DefaultConfig()
	want.EVE = EVEConfig{CharacterID: 42, CharacterName: "Mikko"}
	if err := SaveConfig(configPath, want); err != nil {
		t.Fatal(err)
	}
	storeErr := errors.New("delete denied")
	c := &eveClient{store: &recordingCredentialStore{deleteErr: storeErr}}
	if err := c.logout(io.Discard); err == nil || !strings.Contains(err.Error(), storeErr.Error()) {
		t.Fatalf("logout error = %v", err)
	}
	got, err := LoadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("config changed after delete failure: got %#v, want %#v", got, want)
	}
}

func TestNewEVEClientUsesFiniteHTTPTimeout(t *testing.T) {
	c := newEVEClient()
	if c.httpClient.Timeout <= 0 {
		t.Fatalf("HTTP timeout = %s, want a finite timeout", c.httpClient.Timeout)
	}
}

func TestAuthorizeStopsWhenContextIsCanceled(t *testing.T) {
	oldAuthorize := eveSSOAuthorize
	defer func() { eveSSOAuthorize = oldAuthorize }()
	eveSSOAuthorize = "https://sso.test/authorize"
	ctx, cancel := context.WithCancel(context.Background())
	c := &eveClient{httpClient: &http.Client{}, loginTimeout: time.Minute, openBrowser: func(string) error {
		cancel()
		return nil
	}}
	started := time.Now()
	_, _, err := c.authorize(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("authorize error = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("authorize took %s after cancellation", elapsed)
	}
}

func TestRefreshRejectsHTTPAndPayloadFailures(t *testing.T) {
	tests := []struct {
		name string
		resp *http.Response
		want string
	}{
		{"non-2xx", jsonResponse(http.StatusUnauthorized, `{}`), "refresh EVE authorization: 401 test"},
		{"malformed json", jsonResponse(http.StatusOK, `{`), "unexpected EOF"},
		{"missing refresh token", jsonResponse(http.StatusOK, `{"access_token":"access"}`), "response has no refresh token"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := &eveClient{httpClient: &http.Client{Transport: roundTripper(func(*http.Request) *http.Response { return tc.resp })}}
			_, err := c.refresh(context.Background(), "old")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("refresh error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestRequestJSONSetsHeadersAndReportsFailures(t *testing.T) {
	c := &eveClient{httpClient: &http.Client{Transport: roundTripper(func(r *http.Request) *http.Response {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Authorization") != "Bearer token" {
			t.Fatalf("request = %s, headers = %v", r.Method, r.Header)
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != `{"name":"Jita"}` {
			t.Fatalf("body = %q", data)
		}
		return jsonResponse(http.StatusBadGateway, `{}`)
	})}}
	var destination map[string]any
	err := c.requestJSON(context.Background(), http.MethodPost, "https://esi.test/endpoint", []byte(`{"name":"Jita"}`), "token", &destination)
	if err == nil || !strings.Contains(err.Error(), "502 test") {
		t.Fatalf("requestJSON error = %v", err)
	}

	c.httpClient.Transport = roundTripper(func(*http.Request) *http.Response { return jsonResponse(http.StatusOK, `{`) })
	if err := c.requestJSON(context.Background(), http.MethodGet, "https://esi.test/endpoint", nil, "", &destination); err == nil {
		t.Fatal("requestJSON accepted malformed JSON")
	}
}

func TestCharacterFromJWTRejectsMalformedClaims(t *testing.T) {
	encode := func(payload string) string {
		return "x." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".y"
	}
	tests := []string{
		"not-a-jwt",
		"x.%%%.y",
		encode(`{`),
		encode(`{"sub":"CHARACTER:EVE"}`),
		encode(`{"sub":"CHARACTER:EVE:not-a-number"}`),
	}
	for _, token := range tests {
		if _, err := characterFromJWT(token); err == nil {
			t.Errorf("characterFromJWT(%q) succeeded, want error", token)
		}
	}
}

type roundTripper func(*http.Request) *http.Response

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }

type errorRoundTripper func(*http.Request) (*http.Response, error)

func (f errorRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func jsonResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Status: fmt.Sprintf("%d test", status), Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

type memoryCredentialStore map[string]string

func (s memoryCredentialStore) Set(service, user, password string) error {
	s[service+"/"+user] = password
	return nil
}
func (s memoryCredentialStore) Get(service, user string) (string, error) {
	value, ok := s[service+"/"+user]
	if !ok {
		return "", keyring.ErrNotFound
	}
	return value, nil
}
func (s memoryCredentialStore) Delete(service, user string) error {
	delete(s, service+"/"+user)
	return nil
}

type recordingCredentialStore struct {
	values    map[string]string
	setErr    error
	getErr    error
	deleteErr error
	deleted   []string
}

func (s *recordingCredentialStore) Set(service, user, password string) error {
	if s.setErr != nil {
		return s.setErr
	}
	if s.values == nil {
		s.values = make(map[string]string)
	}
	s.values[service+"/"+user] = password
	return nil
}
func (s *recordingCredentialStore) Get(service, user string) (string, error) {
	if s.getErr != nil {
		return "", s.getErr
	}
	value, ok := s.values[service+"/"+user]
	if !ok {
		return "", keyring.ErrNotFound
	}
	return value, nil
}
func (s *recordingCredentialStore) Delete(service, user string) error {
	key := service + "/" + user
	s.deleted = append(s.deleted, key)
	if s.deleteErr != nil {
		return s.deleteErr
	}
	delete(s.values, key)
	return nil
}

func useIsolatedUserConfigDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	var want string
	switch runtime.GOOS {
	case "windows":
		t.Setenv("APPDATA", dir)
		want = filepath.Join(dir, "iskrona", "config.toml")
	case "darwin":
		t.Setenv("HOME", dir)
		want = filepath.Join(dir, "Library", "Application Support", "iskrona", "config.toml")
	default:
		t.Setenv("XDG_CONFIG_HOME", dir)
		want = filepath.Join(dir, "iskrona", "config.toml")
	}
	path, err := ConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if path != want {
		t.Fatalf("ConfigPath = %q, want %q", path, want)
	}
	return path
}
