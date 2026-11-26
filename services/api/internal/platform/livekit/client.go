// Package livekit provides the server-side LiveKit adapter used by meetings.
package livekit

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/webhook"
	lksdk "github.com/livekit/server-sdk-go/v2"
)

// Config contains server-only LiveKit and Egress storage settings.
type Config struct {
	URL         string
	PublicURL   string
	APIKey      string
	APISecret   string
	TokenTTL    time.Duration
	S3Endpoint  string
	S3Region    string
	S3Bucket    string
	S3AccessKey string
	S3SecretKey string
	S3UseSSL    bool
}

// Client wraps the LiveKit room, Egress and webhook APIs.
type Client struct {
	cfg      Config
	rooms    *lksdk.RoomServiceClient
	egress   *lksdk.EgressClient
	provider auth.KeyProvider
}

// New creates a LiveKit client. Configuration validation belongs to config.Load.
func New(cfg Config) *Client {
	return &Client{
		cfg:      cfg,
		rooms:    lksdk.NewRoomServiceClient(cfg.URL, cfg.APIKey, cfg.APISecret),
		egress:   lksdk.NewEgressClient(cfg.URL, cfg.APIKey, cfg.APISecret),
		provider: auth.NewSimpleKeyProvider(cfg.APIKey, cfg.APISecret),
	}
}

// IssueAccessToken returns a short-lived token scoped to one room.
func (c *Client) IssueAccessToken(identity, displayName, roomName string) (string, error) {
	canPublish, canSubscribe, canPublishData := true, true, true
	token := auth.NewAccessToken(c.cfg.APIKey, c.cfg.APISecret).
		SetIdentity(identity).
		SetName(displayName).
		SetValidFor(c.cfg.TokenTTL).
		SetVideoGrant(&auth.VideoGrant{
			RoomJoin:       true,
			Room:           roomName,
			CanPublish:     &canPublish,
			CanSubscribe:   &canSubscribe,
			CanPublishData: &canPublishData,
		})
	return token.ToJWT()
}

// EnsureRoom creates the room if it does not exist yet. LiveKit rooms are
// shared by every participant, so an already-existing room is a successful
// outcome, including when another join request creates it concurrently.
func (c *Client) EnsureRoom(ctx context.Context, roomName string) error {
	if c.roomExists(ctx, roomName) {
		return nil
	}
	_, createErr := c.rooms.CreateRoom(ctx, &livekit.CreateRoomRequest{Name: roomName})
	if createErr == nil || c.roomExists(ctx, roomName) {
		return nil
	}
	return fmt.Errorf("livekit: create room: %w", createErr)
}

func (c *Client) roomExists(ctx context.Context, roomName string) bool {
	rooms, err := c.rooms.ListRooms(ctx, &livekit.ListRoomsRequest{Names: []string{roomName}})
	return err == nil && len(rooms.GetRooms()) > 0
}

// EndRoom disconnects all participants and removes the room.
func (c *Client) EndRoom(ctx context.Context, roomName string) error {
	_, err := c.rooms.DeleteRoom(ctx, &livekit.DeleteRoomRequest{Room: roomName})
	if err != nil {
		return fmt.Errorf("livekit: delete room: %w", err)
	}
	return nil
}

// StartAudioRecording starts an audio-only room-composite Egress directly to S3.
func (c *Client) StartAudioRecording(ctx context.Context, roomName, objectKey string) (string, error) {
	output := &livekit.EncodedFileOutput{
		FileType:        livekit.EncodedFileType_OGG,
		Filepath:        objectKey,
		DisableManifest: true,
		Output: &livekit.EncodedFileOutput_S3{S3: &livekit.S3Upload{
			AccessKey:      c.cfg.S3AccessKey,
			Secret:         c.cfg.S3SecretKey,
			Region:         c.cfg.S3Region,
			Endpoint:       s3Endpoint(c.cfg.S3Endpoint, c.cfg.S3UseSSL),
			Bucket:         c.cfg.S3Bucket,
			ForcePathStyle: true,
		}},
	}
	info, err := c.egress.StartRoomCompositeEgress(ctx, &livekit.RoomCompositeEgressRequest{
		RoomName:    roomName,
		AudioOnly:   true,
		FileOutputs: []*livekit.EncodedFileOutput{output},
	})
	if err != nil {
		return "", fmt.Errorf("livekit: start audio egress: %w", err)
	}
	if info.GetEgressId() == "" {
		return "", fmt.Errorf("livekit: start audio egress returned an empty egress id")
	}
	return info.GetEgressId(), nil
}

// StopAudioRecording stops an active Egress.
func (c *Client) StopAudioRecording(ctx context.Context, egressID string) error {
	_, err := c.egress.StopEgress(ctx, &livekit.StopEgressRequest{EgressId: egressID})
	if err != nil {
		return fmt.Errorf("livekit: stop audio egress: %w", err)
	}
	return nil
}

// ReceiveWebhook verifies the signature and body checksum before decoding it.
func (c *Client) ReceiveWebhook(r *http.Request) (*livekit.WebhookEvent, error) {
	event, err := webhook.ReceiveWebhookEvent(r, c.provider)
	if err != nil {
		return nil, fmt.Errorf("livekit: verify webhook: %w", err)
	}
	return event, nil
}

func s3Endpoint(endpoint string, useSSL bool) string {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return ""
	}
	if strings.Contains(endpoint, "://") {
		return strings.TrimRight(endpoint, "/")
	}
	scheme := "http"
	if useSSL {
		scheme = "https"
	}
	return scheme + "://" + strings.TrimRight(endpoint, "/")
}
