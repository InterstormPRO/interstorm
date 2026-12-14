package dto

import (
	"time"

	"github.com/google/uuid"

	httpsecretdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/httpsecret"
)

// HttpSecretResponse is one secret value in the settings screen and in the node
// picker. There is deliberately no field carrying the secret: the operator sees
// the label and when it was last changed, and a value already saved can only be
// replaced, never read back.
type HttpSecretResponse struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// ProjectID is the owning project; nil means workspace-wide, which a
	// project-scoped screen shows read-only, like the 1C and drive lists.
	ProjectID *uuid.UUID `json:"project_id"`
	// Reference is the exact string a node config stores ("secret:<uuid>"), so
	// the UI can copy it into a header value without assembling it itself.
	Reference string    `json:"reference"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// HttpSecretsResponse is the secret list.
type HttpSecretsResponse struct {
	Items []HttpSecretResponse `json:"items"`
}

// CreateHttpSecretRequest is the body of POST /http-secrets.
type CreateHttpSecretRequest struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// UpdateHttpSecretRequest is a partial update: a nil Name leaves the label
// alone, and a nil Value keeps the stored secret — which is what the edit form
// sends when the operator only renames the row.
type UpdateHttpSecretRequest struct {
	Name  *string `json:"name"`
	Value *string `json:"value"`
}

// HttpSecretFromEntity maps one secret to its response.
func HttpSecretFromEntity(v *httpsecretdom.Value) HttpSecretResponse {
	return HttpSecretResponse{
		ID:        v.ID,
		Name:      v.Name,
		ProjectID: v.ProjectID,
		Reference: httpsecretdom.Ref(v.ID),
		CreatedAt: v.CreatedAt,
		UpdatedAt: v.UpdatedAt,
	}
}

// HttpSecretsFromEntities maps a list of secrets.
func HttpSecretsFromEntities(values []*httpsecretdom.Value) []HttpSecretResponse {
	out := make([]HttpSecretResponse, 0, len(values))
	for _, v := range values {
		out = append(out, HttpSecretFromEntity(v))
	}
	return out
}
