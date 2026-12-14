package drivesvc

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"

	drivedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/drive"
	drv "github.com/InterstormPRO/interstorm/services/api/internal/platform/drive"
)

// Browse lists one folder for the node panel's folder picker. It is a one-page
// answer (BrowseLimit): the picker navigates folder by folder rather than
// scrolling a whole tree.
func (s *Service) Browse(ctx context.Context, userID uuid.UUID, access drivedom.Access, path string) ([]*drivedom.Entry, error) {
	src, err := s.resolveSource(ctx, userID, access)
	if err != nil {
		return nil, err
	}
	page, err := s.client.ListPage(ctx, src, path, 0, drivedom.BrowseLimit)
	if err != nil {
		return nil, providerError(err)
	}
	out := make([]*drivedom.Entry, 0, len(page.Items))
	for _, item := range page.Items {
		out = append(out, &drivedom.Entry{
			Path:     item.Path,
			Name:     item.Name,
			IsDir:    item.IsDir,
			Checksum: item.Checksum,
			Size:     item.Size,
			Modified: item.Modified,
		})
	}
	return out, nil
}

// resolveSource turns a node's access choice into the provider source the client
// reads with. userID is the member asking (the panel) or uuid.Nil for a run,
// where the account's owner was already checked when the node was saved.
func (s *Service) resolveSource(ctx context.Context, userID uuid.UUID, access drivedom.Access) (drv.Source, error) {
	switch access.Mode {
	case drivedom.AccessPublic:
		key, err := normalizePublicKey(access.PublicKey)
		if err != nil {
			return drv.Source{}, err
		}
		return drv.Source{PublicKey: key}, nil

	case drivedom.AccessConnection:
		if access.ConnectionID == nil {
			return drv.Source{}, drivedom.ErrAccessInvalid
		}
		connection, err := s.repo.GetConnection(ctx, *access.ConnectionID)
		if err != nil {
			return drv.Source{}, err
		}
		token, err := s.connectionToken(ctx, connection)
		if err != nil {
			return drv.Source{}, err
		}
		return drv.Source{Token: token}, nil

	case drivedom.AccessPersonal:
		if access.UserAccountID == nil {
			return drv.Source{}, drivedom.ErrAccessInvalid
		}
		account, err := s.repo.GetUserAccount(ctx, *access.UserAccountID)
		if err != nil {
			return drv.Source{}, err
		}
		if userID != uuid.Nil && account.UserID != userID {
			return drv.Source{}, drivedom.ErrAccountNotOwned
		}
		token, err := s.accountToken(ctx, account)
		if err != nil {
			return drv.Source{}, err
		}
		return drv.Source{Token: token}, nil
	}
	return drv.Source{}, drivedom.ErrAccessInvalid
}

// normalizePublicKey accepts both the share link a person copies out of the web
// UI and the bare key, and rejects anything that is not a Yandex link at all —
// the client would otherwise send a random string to the provider.
func normalizePublicKey(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" || len(value) > drivedom.MaxPublicKeyLength {
		return "", drivedom.ErrPublicKeyInvalid
	}
	if !strings.Contains(value, "://") {
		// A bare key: Yandex's own links are long, a pasted fragment is not.
		if len(value) < 6 {
			return "", drivedom.ErrPublicKeyInvalid
		}
		return value, nil
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return "", drivedom.ErrPublicKeyInvalid
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", drivedom.ErrPublicKeyInvalid
	}
	host := strings.ToLower(parsed.Hostname())
	for _, allowed := range []string{"disk.yandex.ru", "disk.yandex.com", "yadi.sk", "disk.yandex.kz", "disk.yandex.by", "disk.yandex.ua"} {
		if host == allowed || strings.HasSuffix(host, "."+allowed) {
			return value, nil
		}
	}
	return "", fmt.Errorf("%w: host %q", drivedom.ErrPublicKeyInvalid, host)
}
