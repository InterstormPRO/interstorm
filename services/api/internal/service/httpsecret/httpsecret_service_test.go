package httpsecretsvc

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	httpsecretdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/httpsecret"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
)

// fakeRepo stands in for http_secret_values. It keeps whatever the service
// hands it, which is the point: the sealing and the hiding happen above the
// repository, and a test can only see them by watching this boundary.
type fakeRepo struct {
	rows    map[uuid.UUID]*httpsecretdom.Value
	creates []httpsecretdom.Write
	updates []httpsecretdom.Write
	deletes []uuid.UUID
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{rows: map[uuid.UUID]*httpsecretdom.Value{}}
}

func (f *fakeRepo) ListValues(context.Context) ([]*httpsecretdom.Value, error) {
	var out []*httpsecretdom.Value
	for _, v := range f.rows {
		if v.ProjectID == nil {
			out = append(out, strip(v))
		}
	}
	return out, nil
}

func (f *fakeRepo) ListValuesForProject(_ context.Context, projectID uuid.UUID) ([]*httpsecretdom.Value, error) {
	var out []*httpsecretdom.Value
	for _, v := range f.rows {
		if v.ProjectID == nil || *v.ProjectID == projectID {
			out = append(out, strip(v))
		}
	}
	return out, nil
}

// GetValue is the one read allowed to carry the value, mirroring the real
// repository's column list.
func (f *fakeRepo) GetValue(_ context.Context, id uuid.UUID) (*httpsecretdom.Value, error) {
	v, ok := f.rows[id]
	if !ok {
		return nil, httpsecretdom.ErrNotFound
	}
	copied := *v
	return &copied, nil
}

func (f *fakeRepo) CreateValue(_ context.Context, w httpsecretdom.Write, createdBy *uuid.UUID) (*httpsecretdom.Value, error) {
	f.creates = append(f.creates, w)
	v := &httpsecretdom.Value{
		ID: uuid.New(), ProjectID: w.ProjectID, Name: w.Name, CreatedBy: createdBy,
	}
	if w.ValueSecret != nil {
		v.SecretValue = *w.ValueSecret
	}
	f.rows[v.ID] = v
	copied := *v
	return &copied, nil
}

func (f *fakeRepo) UpdateValue(_ context.Context, id uuid.UUID, w httpsecretdom.Write) (*httpsecretdom.Value, error) {
	f.updates = append(f.updates, w)
	cur, ok := f.rows[id]
	if !ok {
		return nil, httpsecretdom.ErrNotFound
	}
	cur.Name = w.Name
	cur.ProjectID = w.ProjectID
	if w.ValueSecret != nil {
		cur.SecretValue = *w.ValueSecret
	}
	copied := *cur
	return &copied, nil
}

func (f *fakeRepo) DeleteValue(_ context.Context, id uuid.UUID) error {
	f.deletes = append(f.deletes, id)
	if _, ok := f.rows[id]; !ok {
		return httpsecretdom.ErrNotFound
	}
	delete(f.rows, id)
	return nil
}

// strip returns a row without its value, the way every list read does.
func strip(v *httpsecretdom.Value) *httpsecretdom.Value {
	copied := *v
	copied.SecretValue = ""
	return &copied
}

func keyHolder(t *testing.T, fill byte) *secret.Encryptor {
	t.Helper()
	enc, err := secret.NewEncryptor([]byte(strings.Repeat(string(rune(fill)), 32)))
	if err != nil {
		t.Fatalf("build encryptor: %v", err)
	}
	return enc
}

// TestCreate_SealsBeforeTheRepository is the at-rest guarantee: the value that
// reaches the row is ciphertext, the value that comes back out of the service is
// nothing at all, and the plaintext still round-trips through Resolve.
func TestCreate_SealsBeforeTheRepository(t *testing.T) {
	repo := newFakeRepo()
	svc := New(repo, keyHolder(t, 'a'))
	creator := uuid.New()

	const plaintext = "Bearer tok_live_9f3a"
	created, err := svc.Create(context.Background(), httpsecretdom.CreateInput{
		Name: "  ЭДО токен  ", Value: plaintext, CreatedBy: &creator,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(repo.creates) != 1 {
		t.Fatalf("repository creates = %d, want 1", len(repo.creates))
	}
	sealed := repo.creates[0].ValueSecret
	if sealed == nil {
		t.Fatal("the repository received no value at all")
	}
	if *sealed == plaintext {
		t.Fatal("the value reached the repository in plaintext")
	}
	opened, err := svc.open(*sealed)
	if err != nil {
		t.Fatalf("the stored value must decrypt: %v", err)
	}
	if opened != plaintext {
		t.Fatalf("round trip = %q, want %q", opened, plaintext)
	}
	if created.SecretValue != "" {
		t.Fatalf("create handed back a value: %q", created.SecretValue)
	}
	if created.Name != "ЭДО токен" {
		t.Fatalf("name = %q, want it trimmed", created.Name)
	}
	if created.CreatedBy == nil || *created.CreatedBy != creator {
		t.Fatalf("created_by = %v", created.CreatedBy)
	}
}

// TestCreate_RejectsInvalidInput is the form's own contract, enforced on the
// server: nothing that would make every referencing node send a malformed
// request may reach the table.
func TestCreate_RejectsInvalidInput(t *testing.T) {
	repo := newFakeRepo()
	svc := New(repo, keyHolder(t, 'a'))

	bad := []struct {
		name string
		in   httpsecretdom.CreateInput
		want error
	}{
		{"blank name", httpsecretdom.CreateInput{Name: "   ", Value: "v"}, httpsecretdom.ErrNameRequired},
		{"over-long name", httpsecretdom.CreateInput{Name: strings.Repeat("n", httpsecretdom.MaxNameLength+1), Value: "v"}, httpsecretdom.ErrNameRequired},
		{"empty value", httpsecretdom.CreateInput{Name: "n", Value: ""}, httpsecretdom.ErrValueRequired},
		{"whitespace value", httpsecretdom.CreateInput{Name: "n", Value: "  \n "}, httpsecretdom.ErrValueRequired},
		{"over-long value", httpsecretdom.CreateInput{Name: "n", Value: strings.Repeat("v", httpsecretdom.MaxValueLength+1)}, httpsecretdom.ErrValueRequired},
	}
	for _, tc := range bad {
		if _, err := svc.Create(context.Background(), tc.in); !errors.Is(err, tc.want) {
			t.Fatalf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
	// The rune count, not the byte count: a Cyrillic token of the maximum length
	// is a legitimate secret, and a byte limit would refuse it.
	if _, err := svc.Create(context.Background(), httpsecretdom.CreateInput{
		Name: "n", Value: strings.Repeat("э", httpsecretdom.MaxValueLength),
	}); err != nil {
		t.Fatalf("a maximum-length multibyte value must be accepted, got %v", err)
	}
	if len(repo.creates) != 1 {
		t.Fatalf("rejected inputs reached the repository: %d writes", len(repo.creates))
	}
}

// TestUpdate_NilValueKeepsTheStoredSecret is the rename case: the edit form
// sends no value when only the label changed, and a rename must never wipe a
// credential.
func TestUpdate_NilValueKeepsTheStoredSecret(t *testing.T) {
	repo := newFakeRepo()
	svc := New(repo, keyHolder(t, 'a'))

	created, err := svc.Create(context.Background(), httpsecretdom.CreateInput{Name: "ЭДО", Value: "first"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.Update(context.Background(), created.ID, httpsecretdom.UpdateInput{Name: strPtr("ЭДО прод")}); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if len(repo.updates) != 1 || repo.updates[0].ValueSecret != nil {
		t.Fatalf("a rename sent a value write: %+v", repo.updates)
	}
	got, err := svc.Resolve(context.Background(), uuid.Nil, created.ID)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got != "first" {
		t.Fatalf("value after a rename = %q, want the stored one kept", got)
	}

	if _, err := svc.Update(context.Background(), created.ID, httpsecretdom.UpdateInput{Value: strPtr("rotated")}); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if repo.updates[1].ValueSecret == nil || *repo.updates[1].ValueSecret == "rotated" {
		t.Fatalf("a new value must be sealed before it is written: %+v", repo.updates[1])
	}
	if _, err := svc.Update(context.Background(), created.ID, httpsecretdom.UpdateInput{Value: strPtr(" ")}); !errors.Is(err, httpsecretdom.ErrValueRequired) {
		t.Fatalf("an empty new value err = %v, want ErrValueRequired", err)
	}
	// A name that arrives trimmed still lands trimmed, and an empty one is
	// refused rather than renaming the row out from under its nodes.
	if _, err := svc.Update(context.Background(), created.ID, httpsecretdom.UpdateInput{Name: strPtr("  ")}); !errors.Is(err, httpsecretdom.ErrNameRequired) {
		t.Fatalf("an empty new name err = %v, want ErrNameRequired", err)
	}
}

// TestResolve_ScopeIsTheOnlyDifferenceADecryptFailure makes the two answers that
// must be indistinguishable indistinguishable, and the one that must be
// actionable actionable.
func TestResolve_ScopeAndDecryption(t *testing.T) {
	repo := newFakeRepo()
	svc := New(repo, keyHolder(t, 'a'))
	owner, stranger := uuid.New(), uuid.New()

	workspace, err := svc.Create(context.Background(), httpsecretdom.CreateInput{Name: "общий", Value: "ws"})
	if err != nil {
		t.Fatalf("create workspace secret: %v", err)
	}
	project, err := svc.Create(context.Background(), httpsecretdom.CreateInput{ProjectID: &owner, Name: "проектный", Value: "pj"})
	if err != nil {
		t.Fatalf("create project secret: %v", err)
	}

	// A workspace secret belongs to nobody, so every project may use it.
	for _, who := range []uuid.UUID{owner, stranger, uuid.Nil} {
		if got, err := svc.Resolve(context.Background(), who, workspace.ID); err != nil || got != "ws" {
			t.Fatalf("workspace secret for %v = %q, %v", who, got, err)
		}
	}
	if got, err := svc.Resolve(context.Background(), owner, project.ID); err != nil || got != "pj" {
		t.Fatalf("owner resolve = %q, %v", got, err)
	}
	// Another project's secret and a row that does not exist answer identically,
	// so the endpoint cannot be used to enumerate ids owned elsewhere.
	if _, err := svc.Resolve(context.Background(), stranger, project.ID); !errors.Is(err, httpsecretdom.ErrNotFound) {
		t.Fatalf("foreign resolve err = %v, want ErrNotFound", err)
	}
	if _, err := svc.Resolve(context.Background(), owner, uuid.New()); !errors.Is(err, httpsecretdom.ErrNotFound) {
		t.Fatalf("missing resolve err = %v, want ErrNotFound", err)
	}

	// A deployment that turned ENCRYPTION_KEY on after the row was written
	// cannot read it. That is not a not-found — the operator has to be told to
	// enter the value again, and the error must not carry what it could not read.
	rotated := New(repo, keyHolder(t, 'b'))
	_, err = rotated.Resolve(context.Background(), owner, project.ID)
	if !errors.Is(err, httpsecretdom.ErrValueUnreadable) {
		t.Fatalf("resolve with another key err = %v, want ErrValueUnreadable", err)
	}
	if strings.Contains(err.Error(), "pj") {
		t.Fatalf("the failure quotes the stored value: %v", err)
	}
}

// TestAvailable_AnswersScopeOnly is why validation has its own port: a rotated
// key must not turn into "this node references a secret that does not exist",
// and no path through validation may surface a value.
func TestAvailable_AnswersScopeOnly(t *testing.T) {
	repo := newFakeRepo()
	svc := New(repo, keyHolder(t, 'a'))
	owner, stranger := uuid.New(), uuid.New()

	project, err := svc.Create(context.Background(), httpsecretdom.CreateInput{ProjectID: &owner, Name: "проектный", Value: "pj"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	workspace, err := svc.Create(context.Background(), httpsecretdom.CreateInput{Name: "общий", Value: "ws"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if err := svc.Available(context.Background(), owner, project.ID); err != nil {
		t.Fatalf("the owning project: %v", err)
	}
	if err := svc.Available(context.Background(), stranger, workspace.ID); err != nil {
		t.Fatalf("a workspace secret is everyone's: %v", err)
	}
	if err := svc.Available(context.Background(), stranger, project.ID); !errors.Is(err, httpsecretdom.ErrNotFound) {
		t.Fatalf("foreign err = %v, want ErrNotFound", err)
	}
	if err := svc.Available(context.Background(), owner, uuid.New()); !errors.Is(err, httpsecretdom.ErrNotFound) {
		t.Fatalf("missing err = %v, want ErrNotFound", err)
	}

	// The unreadable value stays available: its row exists and its scope is
	// right, so the node is valid and only the send will report the rotation.
	rotated := New(repo, keyHolder(t, 'b'))
	if err := rotated.Available(context.Background(), owner, project.ID); err != nil {
		t.Fatalf("a key rotation must not invalidate the reference: %v", err)
	}
}

// TestGetAndListsNeverCarryAValue covers the read paths the settings screen and
// the node's picker use.
func TestGetAndListsNeverCarryAValue(t *testing.T) {
	repo := newFakeRepo()
	svc := New(repo, keyHolder(t, 'a'))
	owner := uuid.New()

	created, err := svc.Create(context.Background(), httpsecretdom.CreateInput{Name: "секрет", Value: "do-not-leak"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.SecretValue != "" {
		t.Fatalf("create returned a value: %q", created.SecretValue)
	}
	got, err := svc.Get(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.SecretValue != "" {
		t.Fatalf("get returned a value: %q", got.SecretValue)
	}
	if _, err := svc.Get(context.Background(), uuid.New()); !errors.Is(err, httpsecretdom.ErrNotFound) {
		t.Fatalf("get of a missing row err = %v, want ErrNotFound", err)
	}

	owned, err := svc.Create(context.Background(), httpsecretdom.CreateInput{ProjectID: &owner, Name: "проектный", Value: "pj"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	all, err := svc.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) != 1 || all[0].ID != created.ID {
		t.Fatalf("workspace list = %+v, want only the unscoped row", all)
	}
	mine, err := svc.ListForProject(context.Background(), owner)
	if err != nil {
		t.Fatalf("list for project: %v", err)
	}
	if len(mine) != 2 {
		t.Fatalf("project list = %+v, want its own row plus the workspace's", mine)
	}
	for _, v := range append(all, mine...) {
		if v.SecretValue != "" {
			t.Fatal("a list carried a value")
		}
		if v.ID == owned.ID && v.ProjectID == nil {
			t.Fatal("a project row lost its scope on the way out")
		}
	}

	if err := svc.Delete(context.Background(), created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	// The row goes and nothing cleans up after it: a node still pointing at it
	// fails its own step with a message that names the fix.
	if err := svc.Available(context.Background(), owner, created.ID); !errors.Is(err, httpsecretdom.ErrNotFound) {
		t.Fatalf("after delete err = %v, want ErrNotFound", err)
	}
}

// TestNoKeyMeansPlaintext documents the deployment fallback the SQL and 1C
// connectors already have: without ENCRYPTION_KEY the value is stored as typed.
// The service's job is then only to stop it leaking on the way out.
func TestNoKeyMeansPlaintext(t *testing.T) {
	repo := newFakeRepo()
	svc := New(repo, nil)

	created, err := svc.Create(context.Background(), httpsecretdom.CreateInput{Name: "локально", Value: "plain-value"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if repo.creates[0].ValueSecret == nil || *repo.creates[0].ValueSecret != "plain-value" {
		t.Fatalf("stored value = %v, want it passed through unsealed", repo.creates[0].ValueSecret)
	}
	got, err := svc.Resolve(context.Background(), uuid.Nil, created.ID)
	if err != nil || got != "plain-value" {
		t.Fatalf("resolve = %q, %v", got, err)
	}

	// Turning the key off afterwards does not make a sealed row unreadable — it
	// makes it read as its own ciphertext, which is what every other
	// connector's keyless fallback does too. The deployment is the broken part
	// at that point, not the row, and inventing an error here would only hide
	// which secret needs re-entering once the key is back.
	sealed := newFakeRepo()
	withKey, err := New(sealed, keyHolder(t, 'a')).Create(context.Background(), httpsecretdom.CreateInput{Name: "n", Value: "v"})
	if err != nil {
		t.Fatalf("create under a key: %v", err)
	}
	blob := sealed.rows[withKey.ID].SecretValue
	if blob == "v" {
		t.Fatal("the row was not sealed under the key")
	}
	if got, err := New(sealed, nil).Resolve(context.Background(), uuid.Nil, withKey.ID); err != nil || got != blob {
		t.Fatalf("keyless resolve = %q, %v; want the stored blob passed through", got, err)
	}
}

func strPtr(v string) *string { return &v }
