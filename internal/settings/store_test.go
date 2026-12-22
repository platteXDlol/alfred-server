package settings

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/weather"

	"github.com/platteXDlol/alfred-server/internal/db"
	"github.com/platteXDlol/alfred-server/internal/secretbox"
)

func newStore(t *testing.T) (*Store, *sql.DB) {
	s, d, _ := newStoreWithBox(t)
	return s, d
}

func newStoreWithBox(t *testing.T) (*Store, *sql.DB, *secretbox.Box) {
	t.Helper()
	d, err := db.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	box, err := secretbox.New(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return NewStore(d, box), d, box
}

// addProvider inserts a provider row directly; the provider package is not needed here.
func addProvider(t *testing.T, d *sql.DB, id string) {
	t.Helper()
	if _, err := d.Exec("INSERT INTO provider (id, name, kind, base_url) VALUES (?, ?, 'openai-compatible', 'http://x')", id, id); err != nil {
		t.Fatal(err)
	}
}

func set(v string) Field { return Field{Set: true, Value: &v} }
func null() Field        { return Field{Set: true} }
func ptr[T any](v T) *T  { return &v }

func TestDefaults(t *testing.T) {
	s, _ := newStore(t)
	got, err := s.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := Settings{AssistantName: "Alfred", FormOfAddress: "", MemorySize: "small", SessionIdleMinutes: 15, Personality: PersonalitySetting{Preset: "butler"}}
	if got != want {
		t.Fatalf("Get = %+v, want %+v", got, want)
	}
}

func TestUpdateChangesOnlyWhatIsSet(t *testing.T) {
	s, d := newStore(t)
	ctx := context.Background()
	addProvider(t, d, "prov_a")

	got, err := s.Update(ctx, Patch{
		FormOfAddress:      ptr("Master"),
		Language:           set("de"),
		MemorySize:         ptr("large"),
		SessionIdleMinutes: ptr(30),
		Models: map[Role]*ModelRef{
			FastModel:    {ProviderID: "prov_a", Model: "llama3.2:3b", ContextTokens: 4096},
			TextToSpeech: {ProviderID: "prov_a", Model: "kokoro", Voice: "bm_george"},
		},
		FastModelAnswers: ptr(true),
		HAURL:            set("http://ha.local:8123"),
		SearchKind:       set("searxng"),
		SearchURL:        set("http://searxng:8080"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.AssistantName != "Alfred" || got.FormOfAddress != "Master" || got.Language == nil || *got.Language != "de" || got.MemorySize != "large" {
		t.Errorf("names = %q, %q", got.AssistantName, got.FormOfAddress)
	}
	if got.Models.FastModel == nil || *got.Models.FastModel != (ModelRef{ProviderID: "prov_a", Model: "llama3.2:3b", ContextTokens: 4096}) || got.SessionIdleMinutes != 30 {
		t.Errorf("fastModel = %+v", got.Models.FastModel)
	}
	if got.Models.TextToSpeech == nil || got.Models.TextToSpeech.Voice != "bm_george" {
		t.Errorf("textToSpeech = %+v", got.Models.TextToSpeech)
	}
	if !got.Models.FastModelAnswers {
		t.Errorf("fastModelAnswers not saved")
	}
	if got.Models.SpeechToText != nil || got.Models.FullModel != nil {
		t.Errorf("unset models = %+v", got.Models)
	}
	if *got.HomeAssistant.URL != "http://ha.local:8123" || *got.Search.Kind != "searxng" || *got.Search.URL != "http://searxng:8080" {
		t.Errorf("services = %+v %+v", got.HomeAssistant, got.Search)
	}

	// Only the fast model is cleared; everything else stays.
	got, err = s.Update(ctx, Patch{Models: map[Role]*ModelRef{FastModel: nil}, SearchKind: null(), Language: null()})
	if err != nil {
		t.Fatal(err)
	}
	if got.Models.FastModel != nil || got.Models.TextToSpeech == nil || !got.Models.FastModelAnswers || got.FormOfAddress != "Master" || got.MemorySize != "large" {
		t.Errorf("after clear = %+v", got)
	}
	if got.Language != nil {
		t.Errorf("language not cleared: %v", *got.Language)
	}
	if got.Search.Kind != nil || got.Search.URL == nil {
		t.Errorf("search after clearing the kind = %+v", got.Search)
	}
}

func TestSecretsAreSealedAndWriteOnly(t *testing.T) {
	s, d, box := newStoreWithBox(t)
	ctx := context.Background()

	got, err := s.Update(ctx, Patch{HAToken: set("ha-secret"), SearchAPIKey: set("search-secret")})
	if err != nil {
		t.Fatal(err)
	}
	if !got.HomeAssistant.HasToken || !got.Search.HasAPIKey {
		t.Fatalf("has flags = %+v %+v", got.HomeAssistant, got.Search)
	}
	var ha, search string
	if err := d.QueryRow("SELECT ha_token_enc, search_api_key_enc FROM settings").Scan(&ha, &search); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains([]byte(ha+search), []byte("secret")) {
		t.Fatalf("stored in plain text: %q %q", ha, search)
	}
	// Each secret is bound to its field, so the two ciphertexts cannot be swapped.
	if tok, err := box.Open(ha, haTokenOwner); err != nil || tok != "ha-secret" {
		t.Fatalf("open HA token = %q, %v", tok, err)
	}
	if _, err := box.Open(search, haTokenOwner); err == nil {
		t.Fatal("search key opens as HA token")
	}

	// Absent keeps, empty or null removes.
	if got, _ = s.Update(ctx, Patch{FormOfAddress: ptr("Sir")}); !got.HomeAssistant.HasToken {
		t.Error("token lost by an unrelated update")
	}
	if got, _ = s.Update(ctx, Patch{HAToken: set(""), SearchAPIKey: null()}); got.HomeAssistant.HasToken || got.Search.HasAPIKey {
		t.Errorf("secrets not removed: %+v %+v", got.HomeAssistant, got.Search)
	}
}

func TestUnknownProvider(t *testing.T) {
	s, _ := newStore(t)
	ref := &ModelRef{ProviderID: "prov_nope", Model: "x"}
	_, err := s.Update(context.Background(), Patch{Models: map[Role]*ModelRef{FullModel: ref, SpeechToText: ref}})
	var unknown *UnknownProviderError
	if !errors.As(err, &unknown) || len(unknown.Roles) != 2 || unknown.Roles[0] != SpeechToText || unknown.Roles[1] != FullModel {
		t.Fatalf("err = %v, want UnknownProviderError for speechToText and fullModel", err)
	}
	if got, _ := s.Get(context.Background()); got.Models.FullModel != nil {
		t.Fatal("a failed update changed the settings")
	}
}

func TestUsedBy(t *testing.T) {
	s, d := newStore(t)
	ctx := context.Background()
	addProvider(t, d, "prov_a")
	addProvider(t, d, "prov_b")
	ref := &ModelRef{ProviderID: "prov_a", Model: "m"}
	if _, err := s.Update(ctx, Patch{Models: map[Role]*ModelRef{SpeechToText: ref, FullModel: ref}}); err != nil {
		t.Fatal(err)
	}
	if roles, err := s.UsedBy(ctx, "prov_a"); err != nil || len(roles) != 2 || roles[0] != SpeechToText || roles[1] != FullModel {
		t.Fatalf("UsedBy(prov_a) = %v, %v", roles, err)
	}
	if roles, _ := s.UsedBy(ctx, "prov_b"); len(roles) != 0 {
		t.Fatalf("UsedBy(prov_b) = %v", roles)
	}
	// The database refuses to delete a provider in use, even if a caller forgets UsedBy.
	if _, err := d.Exec("DELETE FROM provider WHERE id = 'prov_a'"); err == nil {
		t.Fatal("deleting a provider in use succeeded")
	}
}

func TestHomeAssistantConnection(t *testing.T) {
	s, d := newStore(t)
	ctx := context.Background()
	if got, err := s.HomeAssistant(ctx); err != nil || got != (HAConnection{}) {
		t.Fatalf("unset: HomeAssistant = %+v, %v; want zero value", got, err)
	}
	if _, err := s.Update(ctx, Patch{HAURL: set("http://ha:8123"), HAToken: set("tok")}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.HomeAssistant(ctx); err != nil || got != (HAConnection{URL: "http://ha:8123", Token: "tok"}) {
		t.Fatalf("HomeAssistant = %+v, %v", got, err)
	}
	// A replaced secret.key must be reported, not turned into an empty token.
	if _, err := d.Exec("UPDATE settings SET ha_token_enc = 'v1:00:00'"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HomeAssistant(ctx); !errors.Is(err, ErrSecretUnreadable) {
		t.Fatalf("err = %v, want ErrSecretUnreadable", err)
	}
}

func TestSearchConnection(t *testing.T) {
	s, d := newStore(t)
	ctx := context.Background()
	if got, err := s.Search(ctx); err != nil || got != (SearchConnection{}) {
		t.Fatalf("unset: Search = %+v, %v; want zero value", got, err)
	}
	if _, err := s.Update(ctx, Patch{SearchKind: set("brave"), SearchAPIKey: set("key")}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Search(ctx); err != nil || got != (SearchConnection{Kind: "brave", APIKey: "key"}) {
		t.Fatalf("Search = %+v, %v", got, err)
	}
	if _, err := d.Exec("UPDATE settings SET search_api_key_enc = 'v1:00:00'"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Search(ctx); !errors.Is(err, ErrSecretUnreadable) {
		t.Fatalf("err = %v, want ErrSecretUnreadable", err)
	}
}

func TestPersonality(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	if _, err := s.Update(ctx, Patch{PersonalityPreset: ptr("custom")}); !errors.Is(err, ErrPersonalityMissing) {
		t.Fatalf("custom without a saved one: err = %v", err)
	}
	if _, err := s.Update(ctx, Patch{PersonalityPreset: ptr("custom"), PersonalityID: set("pers_nope")}); !errors.Is(err, ErrPersonalityMissing) {
		t.Fatalf("custom with an unknown one: err = %v", err)
	}
	p, err := s.CreatePersonality(ctx, "Pirate", "A pirate.")
	if err != nil || !strings.HasPrefix(p.ID, "pers_") {
		t.Fatalf("CreatePersonality = %+v, %v", p, err)
	}
	if _, err := s.CreatePersonality(ctx, "PIRATE", "x"); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("same name: err = %v", err)
	}
	got, err := s.Update(ctx, Patch{PersonalityPreset: ptr("custom"), PersonalityID: set(p.ID)})
	if err != nil || got.Personality.Preset != "custom" || *got.Personality.CustomID != p.ID || got.Personality.Text != "A pirate." {
		t.Fatalf("chosen = %+v, %v", got.Personality, err)
	}
	if _, err := s.Update(ctx, Patch{PersonalityID: null()}); !errors.Is(err, ErrPersonalityMissing) {
		t.Fatalf("custom losing its choice: err = %v", err)
	}
	if _, err := s.UpdatePersonality(ctx, p.ID, nil, ptr("A grumpy pirate.")); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx); got.Personality.Text != "A grumpy pirate." {
		t.Errorf("text after edit = %q", got.Personality.Text)
	}
	if err := s.DeletePersonality(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx); got.Personality != (PersonalitySetting{Preset: "butler"}) {
		t.Errorf("after deleting the active one = %+v", got.Personality)
	}
	if err := s.DeletePersonality(ctx, p.ID); !errors.Is(err, ErrPersonalityNotFound) {
		t.Errorf("delete twice: err = %v", err)
	}
	if _, err := s.UpdatePersonality(ctx, p.ID, ptr("x"), nil); !errors.Is(err, ErrPersonalityNotFound) {
		t.Errorf("update deleted: err = %v", err)
	}
}

func TestWeatherLocation(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	zurich := weather.Location{Name: "Zürich", Country: "Switzerland", Latitude: 47.36667, Longitude: 8.55}
	got, err := s.Update(ctx, Patch{WeatherSet: true, WeatherLocation: &zurich})
	if err != nil || got.WeatherLocation == nil || *got.WeatherLocation != zurich {
		t.Fatalf("set = %+v, %v", got.WeatherLocation, err)
	}
	if got, _ := s.Update(ctx, Patch{AssistantName: ptr("Jarvis")}); got.WeatherLocation == nil {
		t.Fatal("another change cleared the location")
	}
	if got, err := s.Update(ctx, Patch{WeatherSet: true}); err != nil || got.WeatherLocation != nil {
		t.Fatalf("clear = %+v, %v", got.WeatherLocation, err)
	}
}
