package presenter

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// TASK_REFERENCE_NOT_IN_PROJECT is a client input error, so it needs its own
// case: without one it would fall through to the default branch and be
// reported as a scrubbed 500, hiding the real message from the caller.
func TestStatusAndCodeFor_TaskReferenceNotInProject(t *testing.T) {
	cases := []error{
		taskdom.ErrTaskRefNotInProject,
		fmt.Errorf("task svc: %w", taskdom.ErrTaskRefNotInProject),
	}
	for _, err := range cases {
		status, code := statusAndCodeFor(err)
		if status != http.StatusBadRequest || code != apierr.CodeTaskRefNotInProject {
			t.Fatalf("for %v expected (400,%s), got (%d,%s)", err, apierr.CodeTaskRefNotInProject, status, code)
		}

		w := httptest.NewRecorder()
		Error(w, newTestRequest(""), err)
		var env envelope
		_ = json.Unmarshal(w.Body.Bytes(), &env)
		if w.Code != http.StatusBadRequest || env.ErrorCode != string(apierr.CodeTaskRefNotInProject) {
			t.Fatalf("Error(): %d %s, want 400 %s", w.Code, env.ErrorCode, apierr.CodeTaskRefNotInProject)
		}

		// The same code raised as an *apierr.Error maps to the same status.
		w = httptest.NewRecorder()
		Error(w, newTestRequest(""), apierr.New(apierr.CodeTaskRefNotInProject, "x"))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("apierr %s: status %d, want 400", apierr.CodeTaskRefNotInProject, w.Code)
		}
	}
}
