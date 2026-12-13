// Package settingsdom provides domain entities for instance-wide workspace
// branding: a singleton logo, favicon, and per-theme primary color applied
// across every project, configured from the admin settings page.
package settingsdom

import (
	"math"
	"strings"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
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
	// logo — nil meaning "use the app's default ('Interstorm PRO')".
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
	// Attachment upload limits (migration 000119): what a person may bring into
	// a dialog from their own disk. A file lands in the sandbox working
	// directory of an agent that runs code there, so the shape of what is
	// allowed is an administrator's decision rather than a per-user one, and it
	// is one row for the whole instance because the risk is the instance's.
	//
	// AttachmentBlockedExtensions holds the refused extensions without their
	// leading dots, lowercase; empty means "no blacklist", which the attachment
	// service replaces with its own fallback list rather than with "allow
	// everything" — a cleared text column must never silently open the door.
	AttachmentBlockedExtensions []string
	// AttachmentMaxFileBytes bounds one file. The multipart handler buffers the
	// whole body, so the ceiling also has a hard cap in the attachment domain.
	AttachmentMaxFileBytes int64
	// AttachmentMaxFilesPerTurn/AttachmentMaxTurnBytes bound one message.
	AttachmentMaxFilesPerTurn int
	AttachmentMaxTurnBytes    int64
	// AttachmentPresignedEnabled switches on the path where the browser puts the
	// bytes straight into the object store. It exists because that path needs the
	// store to answer cross-origin PUTs: an instance pointed at a backend that
	// will not is stuck on the form path, and turning this off tells the composer
	// to refuse an oversized file instead of failing mid-upload.
	AttachmentPresignedEnabled bool
	// AttachmentPresignedMaxFileBytes bounds that path. The inline ceiling above
	// does not apply to it: the API never holds those bytes.
	AttachmentPresignedMaxFileBytes int64
	UpdatedAt                       time.Time
	UpdatedBy                       *uuid.UUID
}

// The attachment-limit bounds, stated once because the migration's CHECK, the
// service's validation and the admin form's inputs all have to agree: a
// one-byte file ceiling or a ten-thousand-file turn is a typo, and refusing it
// here is what keeps a stray keystroke from making uploads unusable for the
// whole instance.
const (
	MinAttachmentFileBytes int64 = 1024
	MaxAttachmentFileBytes int64 = 256 * 1024 * 1024

	MinAttachmentFilesPerTurn = 1
	MaxAttachmentFilesPerTurn = 100

	MinAttachmentTurnBytes int64 = 1024 * 1024
	MaxAttachmentTurnBytes int64 = 1024 * 1024 * 1024

	// DefaultAttachmentMaxFileBytes/FilesPerTurn/TurnBytes mirror migration
	// 000119's column defaults, so an instance that never opened the admin form
	// behaves exactly as the stored row says it does.
	DefaultAttachmentMaxFileBytes    int64 = 10 * 1024 * 1024
	DefaultAttachmentMaxFilesPerTurn int   = 10
	DefaultAttachmentMaxTurnBytes    int64 = 40 * 1024 * 1024

	// The direct path's own ceiling: 1 MiB is one multipart part, and 50 MiB is
	// what the attachment domain will hand a sandbox at all.
	MinAttachmentPresignedFileBytes int64 = 1024 * 1024
	MaxAttachmentPresignedFileBytes       = attachmentdom.MaxPresignedFileBytes
)

// AttachmentFileBytesInRange reports whether v is a usable per-file ceiling.
func AttachmentFileBytesInRange(v int64) bool {
	return v >= MinAttachmentFileBytes && v <= MaxAttachmentFileBytes
}

// AttachmentFilesPerTurnInRange reports whether v is a usable per-message count.
func AttachmentFilesPerTurnInRange(v int) bool {
	return v >= MinAttachmentFilesPerTurn && v <= MaxAttachmentFilesPerTurn
}

// AttachmentTurnBytesInRange reports whether v is a usable per-message volume.
func AttachmentTurnBytesInRange(v int64) bool {
	return v >= MinAttachmentTurnBytes && v <= MaxAttachmentTurnBytes
}

// AttachmentPresignedFileBytesInRange reports whether v is a usable ceiling for
// the direct-to-store path.
func AttachmentPresignedFileBytesInRange(v int64) bool {
	return v >= MinAttachmentPresignedFileBytes && v <= MaxAttachmentPresignedFileBytes
}

// NormalizeBlockedExtensions cleans a superadmin-supplied extension list into
// the stored shape: lowercase, no leading dots, no blanks, no duplicates, and
// each entry purely alphanumeric so the value can never become a path or a
// pattern. The result may be empty, which means "no blacklist configured".
func NormalizeBlockedExtensions(in []string) ([]string, bool) {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, raw := range in {
		ext := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(raw, ".")))
		if ext == "" || seen[ext] {
			continue
		}
		for _, r := range ext {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
				return nil, false
			}
		}
		seen[ext] = true
		out = append(out, ext)
	}
	return out, true
}

// ParseBlockedExtensions reads the stored comma-separated column back into the
// domain list, tolerating whitespace and empty entries.
func ParseBlockedExtensions(stored string) []string {
	if strings.TrimSpace(stored) == "" {
		return nil
	}
	parts := strings.Split(stored, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(p, "."))); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// FormatBlockedExtensions renders the domain list back into the stored
// comma-separated column value.
func FormatBlockedExtensions(list []string) string {
	return strings.Join(list, ",")
}

// UploadPolicy is the attachment-domain view of the four upload limits: exactly
// what the conversation service checks before it stores a file a person brought
// from their own disk. An empty extension list means nothing is blocked — the
// superadmin may clear the blacklist deliberately — while a zero or out-of-range
// number falls back to the default the migration seeds, so a row written before
// migration 000119 still describes a usable policy instead of an empty one.
func (s *WorkspaceSettings) UploadPolicy() attachmentdom.UploadPolicy {
	if s == nil {
		return attachmentdom.UploadPolicy{
			BlockedExtensions:     attachmentdom.DefaultBlockedExtensions(),
			MaxFileBytes:          DefaultAttachmentMaxFileBytes,
			MaxFilesPerTurn:       DefaultAttachmentMaxFilesPerTurn,
			MaxTurnBytes:          DefaultAttachmentMaxTurnBytes,
			PresignedEnabled:      true,
			PresignedMaxFileBytes: MaxAttachmentPresignedFileBytes,
		}
	}
	p := attachmentdom.UploadPolicy{
		BlockedExtensions:     s.AttachmentBlockedExtensions,
		MaxFileBytes:          s.AttachmentMaxFileBytes,
		MaxFilesPerTurn:       s.AttachmentMaxFilesPerTurn,
		MaxTurnBytes:          s.AttachmentMaxTurnBytes,
		PresignedEnabled:      s.AttachmentPresignedEnabled,
		PresignedMaxFileBytes: s.AttachmentPresignedMaxFileBytes,
	}
	if !AttachmentFileBytesInRange(p.MaxFileBytes) {
		p.MaxFileBytes = DefaultAttachmentMaxFileBytes
	}
	if !AttachmentFilesPerTurnInRange(p.MaxFilesPerTurn) {
		p.MaxFilesPerTurn = DefaultAttachmentMaxFilesPerTurn
	}
	if !AttachmentTurnBytesInRange(p.MaxTurnBytes) {
		p.MaxTurnBytes = DefaultAttachmentMaxTurnBytes
	}
	if !AttachmentPresignedFileBytesInRange(p.PresignedMaxFileBytes) {
		p.PresignedMaxFileBytes = MaxAttachmentPresignedFileBytes
	}
	return p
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
