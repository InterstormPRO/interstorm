package meetingsvc

import (
	"context"

	"github.com/google/uuid"

	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
)

// providersOrErr returns the resolver or a disabled-feature error. The admin
// settings page is only reachable while meetings are enabled, exactly like
// every other meeting route.
func (s *Service) providersOrErr() (*ProviderService, error) {
	if s.providers == nil || !s.cfg.Meetings.Enabled {
		return nil, meetingdom.ErrMeetingsDisabled
	}
	return s.providers, nil
}

// ProviderSettings returns the stored STT/LLM row without any secret.
func (s *Service) ProviderSettings(ctx context.Context) (*meetingdom.ProviderSettings, error) {
	providers, err := s.providersOrErr()
	if err != nil {
		return nil, err
	}
	return providers.Settings(ctx)
}

// UpdateSTTSettings saves the transcription block only.
func (s *Service) UpdateSTTSettings(ctx context.Context, in meetingdom.STTProviderInput, actorID uuid.UUID) (*meetingdom.ProviderSettings, error) {
	providers, err := s.providersOrErr()
	if err != nil {
		return nil, err
	}
	return providers.UpdateSTT(ctx, in, actorID)
}

// UpdateLLMSettings saves the protocol-provider block only.
func (s *Service) UpdateLLMSettings(ctx context.Context, in meetingdom.LLMProviderInput, actorID uuid.UUID) (*meetingdom.ProviderSettings, error) {
	providers, err := s.providersOrErr()
	if err != nil {
		return nil, err
	}
	return providers.UpdateLLM(ctx, in, actorID)
}

// TestSTTSettings probes the transcription provider with the form's values.
func (s *Service) TestSTTSettings(ctx context.Context, in meetingdom.STTProviderInput) (*meetingdom.ProviderTestResult, error) {
	providers, err := s.providersOrErr()
	if err != nil {
		return nil, err
	}
	return providers.TestSTT(ctx, in)
}

// TestLLMSettings probes the protocol provider with the form's values.
func (s *Service) TestLLMSettings(ctx context.Context, in meetingdom.LLMProviderInput) (*meetingdom.ProviderTestResult, error) {
	providers, err := s.providersOrErr()
	if err != nil {
		return nil, err
	}
	return providers.TestLLM(ctx, in)
}
