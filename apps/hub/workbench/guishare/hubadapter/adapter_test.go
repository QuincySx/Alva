package hubadapter

import (
	"testing"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/workbench/guishare"
)

func TestWrapNilAndInvalidInteractionToken(t *testing.T) {
	t.Parallel()
	if got := Wrap(nil); got != nil {
		t.Fatalf("Wrap(nil) = %v, want nil", got)
	}
	var c clientAdapter
	if c.SameInteraction(guishare.Interaction{Token: "bad"}, guishare.Interaction{Token: "bad"}) {
		t.Fatal("SameInteraction accepted non-product token")
	}
	if err := c.RespondInteraction(t.Context(), "s1", guishare.Interaction{Token: "bad"}, guishare.InteractionResponse{}); err == nil {
		t.Fatal("RespondInteraction accepted non-product token")
	}
	var empty product.Interaction
	if !c.SameInteraction(guishare.Interaction{Token: empty}, guishare.Interaction{Token: empty}) {
		t.Fatal("SameInteraction rejected matching product.Interaction values")
	}
}
