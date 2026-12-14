package mailsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
)

// TaskCreator is the slice of the task service "create a task from this request"
// needs, and *tasksvc.Service satisfies it directly. It stays a one-method port
// rather than the whole service so that the mail package's tests can answer a task
// without a board, and so the direction of the dependency stays visible: mail asks
// the board for work, and nothing asks the board on mail's behalf.
type TaskCreator interface {
	CreateTask(ctx context.Context, in taskdom.CreateTaskInput) (*taskdom.Task, error)
}

// WithTaskCreator attaches the board CreateTaskFromThread writes to. A service
// without one serves every other route; the call answers an error rather than
// creating nothing and reporting success.
func (s *Service) WithTaskCreator(tasks TaskCreator) *Service {
	if tasks != nil {
		s.tasks = tasks
	}
	return s
}

// WithPublicURL is the address the installation is reachable at, used for the single
// link written into a created task's description (see threadURL). An empty value
// leaves the link relative, which is still worth having in a description someone may
// read in the same browser.
func (s *Service) WithPublicURL(publicURL string) *Service {
	s.publicURL = strings.TrimRight(strings.TrimSpace(publicURL), "/")
	return s
}

// maxTaskTitleLength is how much of a request's subject becomes the task's title.
// The board's title field and the annotation's create-task both work to 120, and a
// task carrying a whole email subject is a card nobody reads.
const maxTaskTitleLength = 120

// linkTaskRetries and linkTaskRetryDelay bound the in-process retry on the last
// step: one UPDATE on a row this call already read and already claimed. Retrying it
// shrinks the window in which a client-side timeout leaves a task that exists but is
// not linked. It is not what prevents a duplicate task on a retry — the claim is.
const (
	linkTaskRetries   = 3
	linkTaskRetryTime = 200 * time.Millisecond
)

// CreateTaskFromThread turns a request into a task and links the two, in the one
// call the thread screen's button makes.
//
// Three things are worth stating because each is a failure mode on its own.
//
// A thread that already has a task answers with that task and no second one. The
// screen's button and a client's retry are the same request, and "it created a
// duplicate" is the one outcome a person cannot undo without walking the board.
//
// The claim is taken before the task is created, not after (see
// maildom.Repository.ClaimTaskCreation): the create and the link are separate writes
// with work in between, and a retry landing inside that gap reads the row as having
// no task. A lost claim re-reads the row first, because the winner may have finished
// while this call was looking.
//
// Nothing here changes the triage. Completing the linked task resolves the request —
// the derivation the plan fixes as one-directional — and no part of mail moves a task
// or pre-emptively marks its request in progress. A person who wants that moves it.
func (s *Service) CreateTaskFromThread(ctx context.Context, id uuid.UUID, in maildom.CreateThreadTaskInput) (*maildom.Thread, uuid.UUID, error) {
	thread, err := s.repo.GetThread(ctx, id)
	if err != nil {
		return nil, uuid.Nil, maildom.AsNotFound(err, maildom.ErrThreadNotFound)
	}
	if thread.TaskID != nil {
		return thread, *thread.TaskID, nil
	}
	if s.tasks == nil {
		return nil, uuid.Nil, errors.New("mail svc: task creation is not wired on this installation")
	}
	// tasks.project_id is not null, and a request of a workspace-wide mailbox has no
	// project to put the work in. Refusing beats aiming the task at uuid.Nil.
	if thread.ProjectID == nil {
		return nil, uuid.Nil, errors.New("mail svc: this request belongs to no project, so it cannot produce a task")
	}

	claimed, err := s.repo.ClaimTaskCreation(ctx, id)
	if err != nil {
		return nil, uuid.Nil, err
	}
	if !claimed {
		latest, readErr := s.repo.GetThread(ctx, id)
		if readErr == nil && latest.TaskID != nil {
			return latest, *latest.TaskID, nil
		}
		return nil, uuid.Nil, maildom.ErrTaskCreationInProgress
	}

	letters, err := s.repo.ListMessageHeaders(ctx, id)
	if err != nil {
		return nil, uuid.Nil, err
	}
	task, err := s.tasks.CreateTask(ctx, taskdom.CreateTaskInput{
		ProjectID:    *thread.ProjectID,
		TaskTypeID:   in.TaskTypeID,
		StatusID:     in.StatusID,
		Title:        taskTitle(thread, letters),
		Description:  s.taskDescription(thread, letters),
		Importance:   0,
		AssigneeIDs:  in.AssigneeIDs,
		ReporterID:   &in.ReporterID,
		CustomFields: map[string]any{},
		Tags:         []string{},
	})
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("mail svc: create task from request: %w", err)
	}

	linked, err := s.linkCreatedTask(ctx, id, task.ID)
	if err != nil {
		// The task exists and this says so in its own words: the caller has the id
		// either way, and the screen's next read of the thread will show the link
		// once the write lands. Losing the link silently would be the worse failure.
		return nil, task.ID, fmt.Errorf("mail svc: link created task %s to the request: %w", task.ID, err)
	}
	return linked, task.ID, nil
}

// linkCreatedTask records the link, retrying the write itself, and announces the
// thread once — the same topic a manual link uses, so the task card, the triage row
// and the sidebar all react to a created task identically to a linked one.
func (s *Service) linkCreatedTask(ctx context.Context, threadID, taskID uuid.UUID) (*maildom.Thread, error) {
	var (
		linked *maildom.Thread
		err    error
	)
	for attempt := 0; attempt < linkTaskRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(linkTaskRetryTime):
			}
		}
		linked, err = s.repo.UpdateThread(ctx, threadID, maildom.ThreadPatch{TaskID: &taskID})
		if err == nil {
			s.emitThread(ctx, events.TopicMailThreadUpdated, linked)
			return linked, nil
		}
	}
	return nil, err
}

// taskTitle is the request's subject as a board card's title: whitespace folded, cut
// to maxTaskTitleLength, and falling back to who wrote the newest letter, because a
// subject line is optional in the protocol and the card still needs a name.
func taskTitle(thread *maildom.Thread, letters []*maildom.Message) string {
	title := strings.Join(strings.Fields(thread.Subject), " ")
	if title == "" {
		for i := len(letters) - 1; i >= 0 && title == ""; i-- {
			title = strings.TrimSpace(letters[i].FromAddr)
		}
	}
	if title == "" {
		title = thread.ID.String()
	}
	if utf8.RuneCountInString(title) > maxTaskTitleLength {
		runes := []rune(title)
		title = strings.TrimSpace(string(runes[:maxTaskTitleLength]))
	}
	return title
}

// threadURL is the request's own page. The task's description carries it so the work
// links back to the letters it came from; mail itself never writes to a task row, so
// this plain link is the whole of the traceability in that direction.
func (s *Service) threadURL(thread *maildom.Thread) string {
	project := thread.ProjectIDOrDefault()
	return fmt.Sprintf("%s/projects/%s/mail/%s", s.publicURL, project, thread.ID)
}

// taskDescription writes the new task's description as the BlockNote JSON task
// Service stores everywhere else: the request's link, then one language-neutral
// line naming who wrote it and when.
//
// The letters are deliberately not copied in. A quoted body is a snapshot the thread
// keeps outgrowing — and for most of a mailbox's history there is no body to copy,
// because storing headers only is the point of the activity window. The link is
// always current and always readable, which is the same reasoning the annotation's
// create-task states for writing only its URL.
func (s *Service) taskDescription(thread *maildom.Thread, letters []*maildom.Message) json.RawMessage {
	blocks := []blockNoteParagraph{paragraph(s.threadURL(thread))}
	if line := attribution(letters); line != "" {
		blocks = append(blocks, paragraph(line))
	}
	raw, err := json.Marshal(blocks)
	if err != nil {
		// Every field here is a string, so this cannot fail; an empty document is
		// still a better answer than a nil Description if it somehow did.
		return json.RawMessage(`[{"type":"paragraph","content":[]}]`)
	}
	return raw
}

// attribution names the first incoming letter — the one that asked for something —
// as "who · when". No label and no sentence, because this text lands in a task
// description in a product whose users write nine languages, and a name beside a date
// needs none of them.
func attribution(letters []*maildom.Message) string {
	for _, message := range letters {
		if message.Direction != maildom.DirectionIn {
			continue
		}
		who := strings.TrimSpace(message.FromName)
		if who == "" {
			who = strings.TrimSpace(message.FromAddr)
		}
		when := message.SentAt.Local().Format("2006-01-02 15:04")
		switch {
		case who != "" && !message.SentAt.IsZero():
			return who + " · " + when
		case who != "":
			return who
		case !message.SentAt.IsZero():
			return when
		}
		return ""
	}
	return ""
}

// blockNoteText and blockNoteParagraph are the subset of BlockNote's block JSON this
// package writes, matching the shape task descriptions take elsewhere in the codebase
// (see internal/service/annotation's identical helpers, which are unexported).
type blockNoteText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type blockNoteParagraph struct {
	Type    string          `json:"type"`
	Content []blockNoteText `json:"content"`
}

func paragraph(text string) blockNoteParagraph {
	return blockNoteParagraph{Type: "paragraph", Content: []blockNoteText{{Type: "text", Text: text}}}
}
