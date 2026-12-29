package product

import (
	"errors"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestSettingsMediaReadersInheritOverrideResetAndConflict(t *testing.T) {
	ctx := t.Context()
	s, _ := fixture(t)
	s.Connections = catalogServiceFixture(t)
	u := productConnectionFixture()
	u.Models[0].ImageCapable = true
	c, err := s.Connections.Save(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	reader := c.Reader(c.Models[0])
	session := settingsSession(t, s, "media settings")
	scope := appScope(session.ID)
	view, err := s.Settings.Load(ctx, scope)
	if err != nil || view.Capabilities.MediaFallback != (hub.MediaFallback{}) {
		t.Fatal("not off by default", err)
	}
	stale := view.Fingerprints[SectionMedia]
	desired := view.Capabilities
	desired.MediaFallback.Audio = reader
	if _, err := s.Settings.Save(ctx, scope, SectionMedia, stale, desired); err == nil {
		t.Fatal("image model selected for audio")
	}
	desired.MediaFallback = hub.MediaFallback{Image: reader}
	if _, err = s.Settings.Save(ctx, scope, SectionMedia, stale, desired); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Settings.Save(ctx, scope, SectionMedia, stale, view.Capabilities); !errors.Is(err, ErrSettingsConflict) {
		t.Fatal("stale editor overwrote reader", err)
	}
	effective := func(want hub.MediaReader) {
		t.Helper()
		settings, err := s.EffectiveSettings(ctx, session.ID)
		if err != nil || settings.MediaFallback.Image != want || settings.MediaDecoder.Enabled || settings.MediaEnabled {
			t.Fatal("unexpected effective settings", err, settings.MediaFallback)
		}
	}
	effective(reader)
	if _, err = s.Settings.SetOverride(ctx, session.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Settings.Reset(ctx, scope, SectionMedia); err != nil {
		t.Fatal(err)
	}
	effective(reader)
	private := SettingsScope{SessionID: session.ID}
	if _, err = s.Settings.Reset(ctx, private, SectionMedia); err != nil {
		t.Fatal(err)
	}
	effective(hub.MediaReader{})
	if _, err = s.Settings.SetOverride(ctx, session.ID, false); err != nil {
		t.Fatal(err)
	}
	effective(hub.MediaReader{})
}

func TestCatalogMediaDeclarationsAreNeverInferredFromNames(t *testing.T) {
	raw := []byte(`{"data":[{"id":"vision-audio-video"},{"id":"declared","architecture":{"input_modalities":["text","image","audio"]},"modalities":{"input":["video/mp4"]}}]}`)
	models, _, err := decodeConnectionCatalog("openai_chat", raw)
	if err != nil || len(models) != 2 {
		t.Fatal(err)
	}
	if models[0].AudioCapable || models[0].VideoCapable || models[0].ImageCapable {
		t.Fatal("name used as capability")
	}
	if !models[1].ImageCapable || !models[1].AudioCapable || !models[1].VideoCapable {
		t.Fatal("missed explicit declarations", models)
	}
}
