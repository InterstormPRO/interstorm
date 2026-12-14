package meetingsvc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/config"
	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
	notificationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/notification"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
)

// homeFeedRepo answers only the cross-project read, so a test sees the window
// the service actually asked for instead of a projection through the
// project-scoped List.
type homeFeedRepo struct {
	meetingdom.Repository
	calls    int
	account  uuid.UUID
	from, to time.Time
	limit    int
	meetings []*meetingdom.Meeting
	err      error
}

func (r *homeFeedRepo) ListForAccount(_ context.Context, accountID uuid.UUID, from, to time.Time, limit int, _ *time.Time, _ *uuid.UUID) ([]*meetingdom.Meeting, error) {
	r.calls++
	r.account, r.from, r.to, r.limit = accountID, from, to, limit
	if r.err != nil {
		return nil, r.err
	}
	return r.meetings, nil
}

// inviteNotifyStub counts notification attempts; the organizer auto-invite must
// not reach it, or creating a meeting mails yourself.
type inviteNotifyStub struct{ sent int }

func (s *inviteNotifyStub) NotifyMeetingInvite(context.Context, notificationdom.NotifyMeetingInviteInput) error {
	s.sent++
	return nil
}

func feedService(repo meetingdom.Repository, members *memberRepoStub, notifications NotificationService, enabled bool) *Service {
	return New(repo, &liveKitStub{}, &artifactsStub{}, &taskRepoStub{}, members, notifications, &activityStub{}, nil,
		Config{Meetings: config.MeetingsConfig{Enabled: enabled, MaxDurationMinutes: 480}})
}

// A workspace with meetings switched off has an empty calendar, not a broken
// home page: the read must answer empty rather than ErrMeetingsDisabled.
func TestListForAccountIsSilentWhenMeetingsAreDisabled(t *testing.T) {
	repo := &homeFeedRepo{}
	svc := feedService(repo, &memberRepoStub{}, nil, false)

	meetings, err := svc.ListForAccount(context.Background(), uuid.New(), time.Now().Add(-24*time.Hour), time.Now(), 200, nil, nil)
	if err != nil {
		t.Fatalf("disabled ListForAccount error = %v, want nil", err)
	}
	if len(meetings) != 0 {
		t.Fatalf("disabled ListForAccount returned %d meetings, want 0", len(meetings))
	}
	if repo.calls != 0 {
		t.Fatalf("repository was queried %d times while disabled, want 0", repo.calls)
	}
}

func TestListForAccountForwardsTheWindowAndLimitsThePage(t *testing.T) {
	accountID := uuid.New()
	from := time.Now().Add(-72 * time.Hour).UTC()
	to := time.Now().UTC()
	repo := &homeFeedRepo{meetings: []*meetingdom.Meeting{{ID: uuid.New(), Status: meetingdom.MeetingScheduled}}}
	svc := feedService(repo, &memberRepoStub{}, nil, true)

	meetings, err := svc.ListForAccount(context.Background(), accountID, from, to, 5000, nil, nil)
	if err != nil {
		t.Fatalf("ListForAccount error = %v", err)
	}
	if len(meetings) != 1 {
		t.Fatalf("ListForAccount returned %d meetings, want 1", len(meetings))
	}
	if repo.account != accountID || !repo.from.Equal(from) || !repo.to.Equal(to) {
		t.Fatalf("repo saw account=%v from=%v to=%v, want %v / %v / %v", repo.account, repo.from, repo.to, accountID, from, to)
	}
	// The repository clamps an oversized page; the service must not silently
	// forward a limit that would fetch the whole table.
	if repo.limit != 5000 {
		t.Fatalf("repo limit = %d, want the value forwarded for the repo to clamp", repo.limit)
	}
}

// An inverted or empty window matches nothing in SQL too, but answering it here
// keeps a caller bug from turning into a full-table scan.
func TestListForAccountRejectsAnEmptyWindow(t *testing.T) {
	repo := &homeFeedRepo{}
	svc := feedService(repo, &memberRepoStub{}, nil, true)
	at := time.Now().UTC()

	if _, err := svc.ListForAccount(context.Background(), uuid.New(), at, at, 200, nil, nil); !errors.Is(err, meetingdom.ErrInvalidMeeting) {
		t.Fatalf("empty window error = %v, want ErrInvalidMeeting", err)
	}
	if _, err := svc.ListForAccount(context.Background(), uuid.New(), at.Add(time.Hour), at, 200, nil, nil); !errors.Is(err, meetingdom.ErrInvalidMeeting) {
		t.Fatalf("inverted window error = %v, want ErrInvalidMeeting", err)
	}
	if repo.calls != 0 {
		t.Fatalf("repository was queried %d times for invalid windows, want 0", repo.calls)
	}
}

// The organizer becomes an accepted member of their own meeting through an
// invite row. A participant row would fake presence: StartRecording treats any
// participant whose left_at is NULL as somebody in the room, so a pre-created
// row would let an empty meeting be recorded.
func TestCreateMakesTheOrganizerAnAcceptedMember(t *testing.T) {
	projectID, actorID, memberID := uuid.New(), uuid.New(), uuid.New()
	repo := &meetingRepoStub{}
	notifications := &inviteNotifyStub{}
	members := &memberRepoStub{member: &projectdom.ProjectMember{
		ID: memberID, ProjectID: projectID, AccountID: actorID, MemberType: "human",
	}}
	svc := feedService(repo, members, notifications, true)

	m, err := svc.Create(context.Background(), meetingdom.CreateMeetingInput{ProjectID: projectID, Title: "Standup", ActorID: actorID})
	if err != nil {
		t.Fatalf("Create error = %v", err)
	}
	if len(repo.invites) != 1 {
		t.Fatalf("invites after create = %d, want the organizer's own", len(repo.invites))
	}
	invite := repo.invites[0]
	if invite.Kind != meetingdom.InviteMember || invite.Status != meetingdom.InviteAccepted {
		t.Fatalf("organizer invite = kind %q status %q, want member/accepted", invite.Kind, invite.Status)
	}
	if invite.MemberID == nil || *invite.MemberID != memberID {
		t.Fatalf("organizer invite member = %v, want %s", invite.MemberID, memberID)
	}
	if invite.MeetingID != m.ID {
		t.Fatalf("organizer invite meeting = %v, want %v", invite.MeetingID, m.ID)
	}
	if invite.RespondedAt == nil {
		t.Fatal("an accepted invite must carry the moment it was accepted")
	}
	if len(repo.participants) != 0 {
		t.Fatalf("participants after create = %d, want 0 (presence comes from joining)", len(repo.participants))
	}
	if notifications.sent != 0 {
		t.Fatalf("notifications sent = %d, want 0 (the organizer is not mailed)", notifications.sent)
	}
}

// A role granted through the project resource (no project_members row) must not
// break meeting creation — the feed still sees the meeting through created_by.
func TestCreateWithoutAMemberRowStillCreatesTheMeeting(t *testing.T) {
	projectID, actorID := uuid.New(), uuid.New()
	repo := &meetingRepoStub{}
	svc := feedService(repo, &memberRepoStub{}, &inviteNotifyStub{}, true)

	m, err := svc.Create(context.Background(), meetingdom.CreateMeetingInput{ProjectID: projectID, Title: "Standup", ActorID: actorID})
	if err != nil {
		t.Fatalf("Create error = %v", err)
	}
	if len(repo.invites) != 0 {
		t.Fatalf("invites after create = %d, want none without a member row", len(repo.invites))
	}
	if m.CreatedBy == nil || *m.CreatedBy != actorID {
		t.Fatalf("created_by = %v, want %s", m.CreatedBy, actorID)
	}
}
