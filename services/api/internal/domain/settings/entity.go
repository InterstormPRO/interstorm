// Package settingsdom provides domain entities for instance-wide workspace
// branding: a singleton logo, favicon, and per-theme primary color applied
// across every project, configured from the admin settings page.
package settingsdom

import (
	"math"
	"time"

	"github.com/google/uuid"
)

// CostCurrency is the display currency of every money figure the API hands
// out. Its values are the same 'USD'/'RUB' strings the migration's CHECK and
// the web payload use, so no mapping layer is needed at either edge.
type CostCurrency string

// Cost currencies. Exactly one of them is shown to members at a time — the
// superadmin picks it in the admin settings' "Стоимость" section, and the
// choice is workspace-wide rather than per user so nobody has to learn what
// the pill means in two different ways.
const (
	CostCurrencyUSD CostCurrency = "USD"
	CostCurrencyRUB CostCurrency = "RUB"
)

// Valid reports whether c is one of the two currencies this setting accepts.
func (c CostCurrency) Valid() bool {
	return c == CostCurrencyUSD || c == CostCurrencyRUB
}

// The modifier bounds, stated once here because the migration's CHECK, the
// service's validation and the admin form's inputs all have to agree on them:
// a factor outside 0.1…10 or a rate outside 0.01…100000 is a typo, not a
// business case, and refusing it is what keeps a stray keystroke from
// rewriting every member's spend figure.
const (
	MinCostUSDFactor float64 = 0.1
	MaxCostUSDFactor float64 = 10
	MinCostRubPerUSD float64 = 0.01
	MaxCostRubPerUSD float64 = 100000
	// DefaultCostUSDFactor is what a row that never set a factor behaves with:
	// "show exactly what the provider billed".
	DefaultCostUSDFactor float64 = 1
)

// CostUSDFactorInRange reports whether v is a usable dollar markup.
func CostUSDFactorInRange(v float64) bool {
	return v >= MinCostUSDFactor && v <= MaxCostUSDFactor
}

// CostRubPerUSDInRange reports whether v is a usable purchase rate. nil means
// "not supplied", which is in range — whether it is allowed depends on the
// currency the admin picked.
func CostRubPerUSDInRange(v *float64) bool {
	return v == nil || (*v >= MinCostRubPerUSD && *v <= MaxCostRubPerUSD)
}

// WorkspaceSettings is the singleton branding row. Image fields hold
// object-storage keys for the two server-generated variants (see
// attachmentdom.AvatarService), nil when no image has been uploaded, mirroring
// how AvatarKey/AvatarThumbKey work on users/agents/projects.
type WorkspaceSettings struct {
	LogoKey           *string
	LogoThumbKey      *string
	FaviconKey        *string
	FaviconThumbKey   *string
	PrimaryColorLight *string
	PrimaryColorDark  *string
	// BrandName overrides the product name instance-wide — used as both the
	// browser tab title (<title>) and the wordmark text shown next to the
	// logo — nil meaning "use the app's default ('Paca')".
	BrandName *string
	// FeedbackEnabled shows the in-app "Send feedback" / "Report this issue"
	// entry points. Defaults to true.
	FeedbackEnabled bool
	// CostCurrency/CostUSDFactor/CostRubPerUSD are the cost-display modifiers
	// (migration 000117): the one currency the Диалоги/Прогоны lists show and
	// the two numbers that turn a stored USD amount into it. Dollars are bought
	// dearer than the provider's own pricing says, which is why the factor and
	// the rate are separate fields rather than one derived number.
	CostCurrency CostCurrency
	// CostUSDFactor is the markup applied to a dollar amount, 1 meaning "show
	// exactly what the provider billed".
	CostUSDFactor float64
	// CostRubPerUSD is the purchase price of one dollar in rubles, nil until
	// the admin supplies one — which is what makes CostCurrencyRUB unselectable
	// (see settingssvc.UpdateCostDisplay).
	CostRubPerUSD *float64
	UpdatedAt     time.Time
	UpdatedBy     *uuid.UUID
}

// DisplayCost converts a stored USD amount into the configured display
// currency, or reports nil when it cannot: no cost at all, or the active
// currency has no number behind it yet. The caller decides how to render a
// nil (the web shows "—"), so this never silently falls back to dollars —
// doing so would put the hidden currency back on screen.
func (s *WorkspaceSettings) DisplayCost(costUSD *float64) *float64 {
	if s == nil || costUSD == nil {
		return nil
	}
	var amount float64
	switch s.CostCurrency {
	case CostCurrencyRUB:
		if s.CostRubPerUSD == nil {
			return nil
		}
		amount = *costUSD * *s.CostRubPerUSD
	default:
		amount = *costUSD * s.CostUSDFactor
	}
	// Four decimals is what the web's sub-unit rule can render; rounding here
	// rather than in the UI keeps every consumer of this field agreeing on the
	// number (float products otherwise carry 1e-15 tails).
	rounded := math.Round(amount*10000) / 10000
	return &rounded
}

// ImageSlot discriminates the two image slots a WorkspaceSettings row holds.
type ImageSlot string

// ImageSlot values.
const (
	SlotLogo    ImageSlot = "logo"
	SlotFavicon ImageSlot = "favicon"
)
