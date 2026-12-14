package livekit

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/livekit/protocol/livekit"
	"google.golang.org/protobuf/proto"
)

func testConfig(url string) Config {
	return Config{
		URL: url, APIKey: "test-key", APISecret: "test-secret", TokenTTL: 10 * time.Minute,
		S3Endpoint: "rustfs:9000", S3Region: "us-east-1", S3Bucket: "interstorm",
		S3AccessKey: "access", S3SecretKey: "secret",
	}
}

func TestIssueAccessTokenIsRoomScoped(t *testing.T) {
	client := New(testConfig("http://127.0.0.1:1"))
	token, err := client.IssueAccessToken("account-id", "Alice", "meeting-room")
	if err != nil {
		t.Fatalf("IssueAccessToken: %v", err)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d parts, want JWT", len(parts))
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode token payload: %v", err)
	}
	var claims struct {
		Identity   string         `json:"sub"`
		Name       string         `json:"name"`
		Expires    int64          `json:"exp"`
		VideoGrant map[string]any `json:"video"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatalf("decode claims: %v", err)
	}
	if claims.Identity != "account-id" || claims.Name != "Alice" {
		t.Fatalf("identity claims = %q/%q", claims.Identity, claims.Name)
	}
	if time.Until(time.Unix(claims.Expires, 0)) < 9*time.Minute || time.Until(time.Unix(claims.Expires, 0)) > 11*time.Minute {
		t.Fatalf("token expiry = %s, want about 10m", time.Unix(claims.Expires, 0))
	}
	for key, want := range map[string]any{"roomJoin": true, "room": "meeting-room", "canPublish": true, "canSubscribe": true, "canPublishData": true} {
		if claims.VideoGrant[key] != want {
			t.Errorf("video grant %s = %#v, want %#v", key, claims.VideoGrant[key], want)
		}
	}
	if _, ok := claims.VideoGrant["roomAdmin"]; ok {
		t.Fatal("participant token must not grant room administration")
	}
}

func TestEnsureRoomTreatsExistingRoomAsSuccess(t *testing.T) {
	var creates atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/ListRooms"):
			writeProto(t, w, &livekit.ListRoomsResponse{Rooms: []*livekit.Room{{Name: "meeting-room"}}})
		case strings.HasSuffix(r.URL.Path, "/CreateRoom"):
			creates.Add(1)
			writeProto(t, w, &livekit.Room{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	if err := New(testConfig(server.URL)).EnsureRoom(context.Background(), "meeting-room"); err != nil {
		t.Fatalf("EnsureRoom: %v", err)
	}
	if creates.Load() != 0 {
		t.Fatal("existing room was created again")
	}
}

func TestEnsureRoomHandlesConcurrentCreation(t *testing.T) {
	var lists atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/ListRooms"):
			response := &livekit.ListRoomsResponse{}
			if lists.Add(1) > 1 {
				response.Rooms = []*livekit.Room{{Name: "meeting-room"}}
			}
			writeProto(t, w, response)
		case strings.HasSuffix(r.URL.Path, "/CreateRoom"):
			w.WriteHeader(http.StatusConflict)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	if err := New(testConfig(server.URL)).EnsureRoom(context.Background(), "meeting-room"); err != nil {
		t.Fatalf("EnsureRoom during concurrent creation: %v", err)
	}
}

func TestStartAudioRecordingUsesAudioOnlyS3Egress(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/StartRoomCompositeEgress") {
			http.NotFound(w, r)
			return
		}
		var request livekit.RoomCompositeEgressRequest
		if err := proto.Unmarshal(mustReadBody(t, r), &request); err != nil {
			t.Errorf("decode egress request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if request.GetRoomName() != "meeting-room" || !request.GetAudioOnly() {
			t.Errorf("egress request room/audio = %q/%v", request.GetRoomName(), request.GetAudioOnly())
		}
		if len(request.GetFileOutputs()) != 1 {
			t.Errorf("file outputs = %d, want 1", len(request.GetFileOutputs()))
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		output := request.GetFileOutputs()[0]
		if output.GetFileType() != livekit.EncodedFileType_OGG || output.GetFilepath() != "meetings/project/meeting/egress.ogg" {
			t.Errorf("egress output = %s %q", output.GetFileType(), output.GetFilepath())
		}
		if output.GetS3().GetBucket() != "interstorm" || output.GetS3().GetEndpoint() != "http://rustfs:9000" {
			t.Errorf("egress S3 output = %#v", output.GetS3())
		}
		writeProto(t, w, &livekit.EgressInfo{EgressId: "egress-1"})
	}))
	defer server.Close()

	id, err := New(testConfig(server.URL)).StartAudioRecording(context.Background(), "meeting-room", "meetings/project/meeting/egress.ogg")
	if err != nil {
		t.Fatalf("StartAudioRecording: %v", err)
	}
	if id != "egress-1" {
		t.Fatalf("egress id = %q", id)
	}
}

func TestReceiveWebhookRejectsInvalidSignature(t *testing.T) {
	client := New(testConfig("http://127.0.0.1:1"))
	request := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/livekit", strings.NewReader(`{"id":"event-1","event":"room_started"}`))
	if _, err := client.ReceiveWebhook(request); err == nil {
		t.Fatal("unsigned webhook was accepted")
	}
}

func TestReceiveWebhookAcceptsValidSignatureAndChecksum(t *testing.T) {
	body := `{"id":"event-1","event":"room_started","room":{"name":"meeting-room"}}`
	digest := sha256.Sum256([]byte(body))
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"iss": "test-key", "exp": time.Now().Add(time.Minute).Unix(),
		"sha256": base64.StdEncoding.EncodeToString(digest[:]),
	}).SignedString([]byte("test-secret"))
	if err != nil {
		t.Fatalf("sign webhook token: %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/livekit", strings.NewReader(body))
	request.Header.Set("Authorization", token)

	event, err := New(testConfig("http://127.0.0.1:1")).ReceiveWebhook(request)
	if err != nil {
		t.Fatalf("ReceiveWebhook: %v", err)
	}
	if event.GetId() != "event-1" || event.GetEvent() != "room_started" || event.GetRoom().GetName() != "meeting-room" {
		t.Fatalf("decoded webhook = %#v", event)
	}
}

func writeProto(t *testing.T, w http.ResponseWriter, message proto.Message) {
	t.Helper()
	data, err := proto.Marshal(message)
	if err != nil {
		t.Fatalf("marshal protobuf response: %v", err)
	}
	w.Header().Set("Content-Type", "application/protobuf")
	_, _ = w.Write(data)
}

func mustReadBody(t *testing.T, r *http.Request) []byte {
	t.Helper()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatalf("read request: %v", err)
	}
	return body
}
