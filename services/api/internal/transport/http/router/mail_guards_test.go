package router

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/authz/iam"
)

// Mail splits into three actions on purpose (see iam/actions.go): mail:read
// shows what is already stored, mail:write answers a request and moves its
// triage, mail:connect touches the mailbox and reaches the provider. A role
// that can read a team's inbox must not be able to answer a client in its name,
// and the person who hooked the address up is not automatically the one who
// replies through it.
func TestGuardsIAM_MailReadWriteConnect(t *testing.T) {
	project := uuid.NewString()
	other := uuid.NewString()
	res := "project/" + project + "/*"
	read := func(g guards) func(http.Handler) http.Handler { return g.Project(iam.ActionMailRead) }
	write := func(g guards) func(http.Handler) http.Handler { return g.Project(iam.ActionMailWrite) }
	connect := func(g guards) func(http.Handler) http.Handler { return g.Project(iam.ActionMailConnect) }

	runIAMGateCases(t, project, []iamGateCase{
		{name: "read role reads", authenticated: true, want: http.StatusNoContent,
			grants: []iam.Grant{projectRole(project, allow([]string{"mail:read"}, res))}},
		{name: "wildcard reads", authenticated: true, want: http.StatusNoContent,
			grants: []iam.Grant{projectRole(project, allow([]string{"mail:*"}, res))}},
		{name: "write-only role reads", authenticated: true, want: http.StatusForbidden,
			grants: []iam.Grant{projectRole(project, allow([]string{"mail:write"}, res))}},
		{name: "connect-only role reads", authenticated: true, want: http.StatusForbidden,
			grants: []iam.Grant{projectRole(project, allow([]string{"mail:connect"}, res))}},
		{name: "another project's mail role", authenticated: true, want: http.StatusForbidden,
			grants: []iam.Grant{projectRole(other, allow([]string{"mail:*"}, "project/"+other+"/*"))}},
		{name: "no grants", authenticated: true, want: http.StatusForbidden},
		{name: "anonymous", want: http.StatusUnauthorized},
	}, read)

	// Answering and triaging. A reader cannot send, and the person who connected
	// the mailbox is not automatically the one who replies through it.
	runIAMGateCases(t, project, []iamGateCase{
		{name: "write role writes", authenticated: true, want: http.StatusNoContent,
			grants: []iam.Grant{projectRole(project, allow([]string{"mail:write"}, res))}},
		{name: "read role cannot write", authenticated: true, want: http.StatusForbidden,
			grants: []iam.Grant{projectRole(project, allow([]string{"mail:read"}, res))}},
		{name: "connect role cannot write", authenticated: true, want: http.StatusForbidden,
			grants: []iam.Grant{projectRole(project, allow([]string{"mail:connect"}, res))}},
		{name: "explicit deny wins over mail:*", authenticated: true, want: http.StatusForbidden,
			grants: []iam.Grant{projectRole(project, allow([]string{"mail:*"}, res), deny([]string{"mail:write"}, res))}},
	}, write)

	// Reaching the provider. Connecting is the action that spends the stored
	// credential, so it is neither of the two mail-content actions.
	runIAMGateCases(t, project, []iamGateCase{
		{name: "connect role connects", authenticated: true, want: http.StatusNoContent,
			grants: []iam.Grant{projectRole(project, allow([]string{"mail:connect"}, res))}},
		{name: "read role cannot connect", authenticated: true, want: http.StatusForbidden,
			grants: []iam.Grant{projectRole(project, allow([]string{"mail:read"}, res))}},
		{name: "write role cannot connect", authenticated: true, want: http.StatusForbidden,
			grants: []iam.Grant{projectRole(project, allow([]string{"mail:write"}, res))}},
	}, connect)
}

// Marking a request seen clears the unread badge for the whole team, which
// happens by merely opening it. It therefore rides on mail:read: a gate on
// mail:write would make an honest read of a request fail halfway, leaving the
// badge lit for someone who is allowed to look at it.
func TestGuardsIAM_MailSeenNeedsOnlyRead(t *testing.T) {
	project := uuid.NewString()
	res := "project/" + project + "/*"
	read := func(g guards) func(http.Handler) http.Handler { return g.Project(iam.ActionMailRead) }

	runIAMGateCases(t, project, []iamGateCase{
		{name: "reader marks seen", authenticated: true, want: http.StatusNoContent,
			grants: []iam.Grant{projectRole(project, allow([]string{"mail:read"}, res))}},
		{name: "nobody", authenticated: true, want: http.StatusForbidden},
	}, read)
}

// Turning a request into a task is two capabilities at once: it answers the
// mail tab and it adds a card to the project's board. The route declares both
// actions, so a role that may write mail but never create tasks (a support role
// on a board owned by the delivery team) is stopped here rather than through the
// back door. TaskCreate's own attribute conditions are tested where that gate is
// defined; this is the action half.
func TestGuardsIAM_MailTaskCreationNeedsBothActions(t *testing.T) {
	project := uuid.NewString()
	res := "project/" + project + "/*"
	gate := func(g guards) func(http.Handler) http.Handler {
		return g.Project(iam.ActionMailWrite, iam.ActionTasksWrite)
	}

	runIAMGateCases(t, project, []iamGateCase{
		{name: "mail:write + tasks:write", authenticated: true, want: http.StatusNoContent,
			grants: []iam.Grant{projectRole(project, allow([]string{"mail:write", "tasks:write"}, res))}},
		{name: "mail:write alone", authenticated: true, want: http.StatusForbidden,
			grants: []iam.Grant{projectRole(project, allow([]string{"mail:write"}, res))}},
		{name: "tasks:write alone", authenticated: true, want: http.StatusForbidden,
			grants: []iam.Grant{projectRole(project, allow([]string{"tasks:write"}, res))}},
		{name: "one statement covering both", authenticated: true, want: http.StatusNoContent,
			grants: []iam.Grant{projectRole(project, allow([]string{"mail:write", "tasks:write", "projects:*"}, res))}},
	}, gate)
}

// A mail consent application is workspace configuration: it decides where every
// project's members are sent to authenticate. It sits on the global
// settings:write root, so no project role - however wide - may reach it.
func TestGuardsIAM_MailOAuthApplicationsAreGlobal(t *testing.T) {
	project := uuid.NewString()
	gate := func(g guards) func(http.Handler) http.Handler { return g.Global(iam.ActionSettingsWrite) }

	runIAMGateCases(t, project, []iamGateCase{
		{name: "platform settings:write", authenticated: true, want: http.StatusNoContent,
			grants: []iam.Grant{platformRole(allow([]string{"settings:write"}, "settings"))}},
		{name: "platform everything", authenticated: true, want: http.StatusNoContent,
			grants: []iam.Grant{platformRole(allow([]string{"*"}, "*"))}},
		{name: "settings:write on the wildcard root", authenticated: true, want: http.StatusNoContent,
			grants: []iam.Grant{platformRole(allow([]string{"settings:write"}, "*"))}},
		{name: "project settings:write", authenticated: true, want: http.StatusForbidden,
			grants: []iam.Grant{projectRole(project, allow([]string{"settings:write"}, "project/"+project+"/*"))}},
		{name: "project mail:connect", authenticated: true, want: http.StatusForbidden,
			grants: []iam.Grant{projectRole(project, allow([]string{"mail:connect"}, "project/"+project+"/*"))}},
		{name: "anonymous", want: http.StatusUnauthorized},
	}, gate)
}
