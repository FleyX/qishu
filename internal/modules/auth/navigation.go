package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"qishu/internal/database/schema"
)

type Link struct {
	Name        string `json:"name"`
	Icon        string `json:"icon"`
	Description string `json:"description"`
	Group       string `json:"group"`
	Position    int64  `json:"position"`
	Internal    string `json:"internal"`
	External    string `json:"external"`
}
type Entry struct {
	ID       string `json:"id"`
	Favorite bool   `json:"favorite"`
	Link     Link   `json:"link"`
}
type Navigation struct {
	Mode  string  `json:"mode"`
	Links []Entry `json:"links"`
}
type NavigationChange struct {
	Action    string `json:"action"`
	ID        string `json:"id"`
	Link      Link   `json:"link"`
	Mode      string `json:"mode"`
	Confirmed bool   `json:"confirmed"`
}

func webAddress(raw string) bool {
	if raw == "" {
		return true
	}
	// 浏览器会把反斜线当作分隔符，拒绝有歧义的地址和内嵌身份信息。
	if len(raw) > 1024 || strings.Contains(raw, "\\") || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if u.Port() != "" {
		p, err := strconv.ParseUint(u.Port(), 10, 16)
		return err == nil && p != 0
	}
	return true
}

func (l Link) valid() bool {
	switch l.Icon {
	case "grid", "monitor", "document", "folder":
	default:
		return false
	}
	return l.Name != "" && utf8.RuneCountInString(l.Name) <= 64 && utf8.RuneCountInString(l.Group) <= 64 && utf8.RuneCountInString(l.Description) <= 200 && l.Position >= 0 && l.Position <= 9999 && (l.Internal != "" || l.External != "") && webAddress(l.Internal) && webAddress(l.External)
}

func (s *Service) Navigation(ctx context.Context, token string) (Navigation, error) {
	out := Navigation{Links: []Entry{}}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	a, err := s.account(ctx, q, token)
	if err != nil {
		return out, err
	}
	out.Mode, err = q.AccessMode(ctx, a.ID)
	if err == sql.ErrNoRows {
		out.Mode = "internal"
	} else if err != nil {
		return out, err
	}
	rows, err := q.Navigation(ctx, a.ID)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		l := Link{r.Name, r.Icon, r.Description, r.GroupName, r.Position, r.Internal, r.External}
		if !l.valid() {
			return out, Invalid
		}
		out.Links = append(out.Links, Entry{r.ID, r.LinkID.Valid, l})
	}
	return out, tx.Commit()
}

func (s *Service) ChangeNavigation(ctx context.Context, token string, m NavigationChange) (err error) {
	e := event{"?", "navigation_change", "-"}
	defer s.failed(ctx, &e, &err)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	a, err := s.account(ctx, q, token)
	if err != nil {
		return err
	}
	e.actor = a.Username
	var n int64 = 1
	switch m.Action {
	case "mode":
		if m.Mode != "internal" && m.Mode != "external" {
			return Invalid
		}
		err = q.SetMode(ctx, schema.SetModeParams{AccountID: a.ID, Mode: m.Mode})
	case "favorite":
		n, err = q.Favorite(ctx, schema.FavoriteParams{AccountID: a.ID, ID: m.ID})
	case "unfavorite":
		n, err = q.Unfavorite(ctx, schema.UnfavoriteParams{AccountID: a.ID, LinkID: m.ID})
	case "create", "update", "delete":
		if a.Role != "admin" {
			return Forbidden
		}
		if m.Action == "delete" {
			if !m.Confirmed {
				return Confirmation
			}
			n, err = q.DeleteLink(ctx, m.ID)
		} else {
			l := m.Link
			l.Name = strings.TrimSpace(l.Name)
			l.Group = strings.TrimSpace(l.Group)
			if !l.valid() {
				return Invalid
			}
			p := schema.CreateLinkParams{Name: l.Name, Icon: l.Icon, Description: l.Description, GroupName: l.Group, Position: l.Position, Internal: l.Internal, External: l.External, ID: m.ID}
			if m.Action == "create" {
				m.ID = rand.Text()
				p.ID = m.ID
				err = q.CreateLink(ctx, p)
			} else {
				n, err = q.UpdateLink(ctx, schema.UpdateLinkParams(p))
			}
		}
	default:
		return Invalid
	}
	if err != nil {
		return err
	}
	if n == 0 {
		return Missing
	}
	e.action = "navigation_" + m.Action
	e.target = m.ID
	if m.Action == "mode" {
		e.target = a.Username
	}
	if err = s.record(ctx, q, e, "success"); err != nil {
		return err
	}
	if err = q.Touch(ctx, schema.TouchParams{Digest: digest(token), LastSeen: s.now().UnixNano()}); err != nil {
		return err
	}
	return tx.Commit()
}
