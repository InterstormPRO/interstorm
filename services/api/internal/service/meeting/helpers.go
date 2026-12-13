package meetingsvc

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
)

func memberRole(m *meetingdom.Meeting, actorID uuid.UUID) meetingdom.ParticipantRole {
	if m.CreatedBy != nil && *m.CreatedBy == actorID {
		return meetingdom.ParticipantHost
	}
	return meetingdom.ParticipantAttendee
}

func actorOrCreator(m *meetingdom.Meeting) uuid.UUID {
	if m.CreatedBy == nil {
		return uuid.Nil
	}
	return *m.CreatedBy
}

func protocolCommentText(m *meetingdom.Meeting, markdown string) string {
	return fmt.Sprintf("Meeting protocol for **%s** is ready.\n\n%s", m.Title, markdown)
}

// BuildProtocolMarkdown creates the editable initial protocol from a transcript.
func BuildProtocolMarkdown(m *meetingdom.Meeting, transcript string, segments []meetingdom.TranscriptSegment, participants []*meetingdom.MeetingParticipant) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", m.Title)
	fmt.Fprintf(&b, "- Date: %s\n- Project: %s\n", m.ScheduledAt.Format(time.RFC3339), m.ProjectID)
	if len(participants) > 0 {
		b.WriteString("- Participants: ")
		names := make([]string, 0, len(participants))
		for _, p := range participants {
			names = append(names, p.DisplayName)
		}
		b.WriteString(strings.Join(names, ", "))
		b.WriteString("\n")
	}
	b.WriteString("\n## Transcript\n\n")
	if len(segments) > 0 {
		for _, segment := range segments {
			text := strings.TrimSpace(segment.Text)
			if text == "" {
				continue
			}
			fmt.Fprintf(&b, "`%s` %s\n\n", formatTranscriptTime(segment.Start), text)
		}
	} else {
		b.WriteString(strings.TrimSpace(transcript))
		b.WriteString("\n")
	}
	return b.String()
}

func newGuestToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func timePtr(t time.Time) *time.Time { return &t }

func formatTranscriptTime(seconds float64) string {
	if seconds < 0 {
		seconds = 0
	}
	total := int(seconds)
	return fmt.Sprintf("%02d:%02d:%02d", total/3600, (total%3600)/60, total%60)
}
