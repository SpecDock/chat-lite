package themes

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"chatlite/internal/platform/idgen"
)

var (
	ErrNotFound   = errors.New("主题不存在")
	ErrForbidden  = errors.New("无权操作该主题")
	ErrBuiltin    = errors.New("内置主题不能修改或删除")
	ErrNotApplied = errors.New("尚未应用该主题")
)

type Theme struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Scheme        string `json:"scheme"`
	Tokens        Tokens `json:"tokens"`
	Source        string `json:"source"`
	OwnerUserID   string `json:"-"`
	AuthorName    string `json:"authorName"`
	Published     bool   `json:"published"`
	PublishedAt   string `json:"-"`
	MarketVisible bool   `json:"-"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
}

type Item struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Scheme     string `json:"scheme"`
	Tokens     Tokens `json:"tokens"`
	Source     string `json:"source"`
	Builtin    bool   `json:"builtin"`
	Owned      bool   `json:"owned"`
	Applied    bool   `json:"applied"`
	Active     bool   `json:"active"`
	Published  bool   `json:"published"`
	AuthorName string `json:"authorName"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
}

type Payload struct {
	MyThemes      []Item `json:"myThemes"`
	Market        []Item `json:"market"`
	ActiveThemeID string `json:"activeThemeId"`
	ActiveTheme   Item   `json:"activeTheme"`
}

type UpdateInput struct {
	Name   *string
	Scheme *string
	Tokens map[string]string
}

const themeColumns = `id, name, scheme, tokens, source, owner_user_id, author_name, published, published_at, market_visible, created_at, updated_at`

func scanTheme(row interface{ Scan(...any) error }) (Theme, error) {
	var t Theme
	var raw []byte
	var owner, publishedAt *string
	err := row.Scan(&t.ID, &t.Name, &t.Scheme, &raw, &t.Source, &owner, &t.AuthorName, &t.Published, &publishedAt, &t.MarketVisible, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return Theme{}, err
	}
	t.Tokens = Tokens{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &t.Tokens)
	}
	t.Tokens = fillTokenDefaults(t.Scheme, t.Tokens)
	if owner != nil {
		t.OwnerUserID = *owner
	}
	if publishedAt != nil {
		t.PublishedAt = *publishedAt
	}
	return t, nil
}

func EnsureBuiltinThemes(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return nil
	}
	now := idgen.NowISO()
	for _, theme := range BuiltinThemes() {
		raw, err := json.Marshal(theme.Tokens)
		if err != nil {
			return err
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO themes (id,name,scheme,tokens,source,owner_user_id,author_name,published,market_visible,created_at,updated_at)
			VALUES ($1,$2,$3,$4::jsonb,'builtin',NULL,'',FALSE,FALSE,$5,$5)
			ON CONFLICT (id) DO UPDATE SET name=EXCLUDED.name, scheme=EXCLUDED.scheme, tokens=EXCLUDED.tokens, source='builtin', updated_at=EXCLUDED.updated_at`,
			theme.ID, theme.Name, theme.Scheme, string(raw), now); err != nil {
			return err
		}
	}
	return nil
}

func GetTheme(ctx context.Context, pool *pgxpool.Pool, id string) (Theme, error) {
	if pool == nil || strings.TrimSpace(id) == "" {
		return Theme{}, ErrNotFound
	}
	t, err := scanTheme(pool.QueryRow(ctx, `SELECT `+themeColumns+` FROM themes WHERE id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Theme{}, ErrNotFound
	}
	return t, err
}

func accessible(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, userID string, t Theme) bool {
	if t.Source == "builtin" || t.OwnerUserID == userID {
		return true
	}
	if t.Published && t.MarketVisible && t.Source == "user" {
		return true
	}
	var exists bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM user_themes WHERE user_id=$1 AND theme_id=$2)`, userID, t.ID).Scan(&exists)
	return err == nil && exists
}

func getActiveID(ctx context.Context, pool *pgxpool.Pool, userID string) string {
	var id *string
	_ = pool.QueryRow(ctx, `SELECT active_theme_id FROM user_theme_state WHERE user_id=$1`, userID).Scan(&id)
	if id == nil || strings.TrimSpace(*id) == "" {
		return BuiltinDefaultID
	}
	return *id
}

func setActiveTx(ctx context.Context, tx pgx.Tx, userID, themeID string) error {
	now := idgen.NowISO()
	_, err := tx.Exec(ctx, `INSERT INTO user_theme_state (user_id,active_theme_id,updated_at) VALUES ($1,$2,$3)
		ON CONFLICT (user_id) DO UPDATE SET active_theme_id=EXCLUDED.active_theme_id, updated_at=EXCLUDED.updated_at`, userID, themeID, now)
	return err
}

func GetActiveTheme(ctx context.Context, pool *pgxpool.Pool, userID string) (Theme, error) {
	if err := EnsureBuiltinThemes(ctx, pool); err != nil {
		return Theme{}, err
	}
	id := getActiveID(ctx, pool, userID)
	t, err := GetTheme(ctx, pool, id)
	if err != nil {
		t, err = GetTheme(ctx, pool, BuiltinDefaultID)
		if err != nil {
			return Theme{}, err
		}
		return t, nil
	}
	if !accessible(ctx, pool, userID, t) {
		t, err = GetTheme(ctx, pool, BuiltinDefaultID)
		if err != nil {
			return Theme{}, err
		}
	}
	return t, nil
}

func toItem(t Theme, userID, activeID string, hasApplied bool) Item {
	applied := t.Source == "builtin" || t.OwnerUserID == userID || hasApplied
	return Item{
		ID: t.ID, Name: t.Name, Scheme: t.Scheme, Tokens: t.Tokens, Source: t.Source,
		Builtin: t.Source == "builtin", Owned: t.OwnerUserID == userID && t.Source == "user",
		Applied: applied, Active: t.ID == activeID, Published: t.Published, AuthorName: t.AuthorName,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
}

func ListForUser(ctx context.Context, pool *pgxpool.Pool, userID string) (Payload, error) {
	out := Payload{MyThemes: []Item{}, Market: []Item{}}
	if err := EnsureBuiltinThemes(ctx, pool); err != nil {
		return out, err
	}
	activeID := getActiveID(ctx, pool, userID)
	active, err := GetActiveTheme(ctx, pool, userID)
	if err != nil {
		return out, err
	}
	out.ActiveThemeID = active.ID
	out.ActiveTheme = toItem(active, userID, active.ID, false)

	rows, err := pool.Query(ctx, `SELECT t.id, t.name, t.scheme, t.tokens, t.source, t.owner_user_id, t.author_name, t.published, t.published_at, t.market_visible,
			t.created_at, t.updated_at,
			EXISTS(SELECT 1 FROM user_themes ut WHERE ut.user_id=$1 AND ut.theme_id=t.id)
		FROM themes t
		WHERE t.source='builtin' OR t.owner_user_id=$1
		   OR EXISTS(SELECT 1 FROM user_themes ut WHERE ut.user_id=$1 AND ut.theme_id=t.id)
		ORDER BY CASE t.id WHEN $2 THEN 0 WHEN $3 THEN 1 WHEN $4 THEN 2 ELSE 3 END, t.created_at ASC, t.id ASC`,
		userID, BuiltinDefaultID, BuiltinLightID, BuiltinDarkID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var t Theme
		var raw []byte
		var owner, publishedAt *string
		var applied bool
		if err := rows.Scan(&t.ID, &t.Name, &t.Scheme, &raw, &t.Source, &owner, &t.AuthorName, &t.Published, &publishedAt, &t.MarketVisible, &t.CreatedAt, &t.UpdatedAt, &applied); err != nil {
			rows.Close()
			return out, err
		}
		if owner != nil {
			t.OwnerUserID = *owner
		}
		t.Tokens = Tokens{}
		_ = json.Unmarshal(raw, &t.Tokens)
		t.Tokens = fillTokenDefaults(t.Scheme, t.Tokens)
		out.MyThemes = append(out.MyThemes, toItem(t, userID, activeID, applied))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	rows, err = pool.Query(ctx, `SELECT t.id, t.name, t.scheme, t.tokens, t.source, t.owner_user_id, t.author_name, t.published, t.published_at, t.market_visible,
			t.created_at, t.updated_at,
			EXISTS(SELECT 1 FROM user_themes ut WHERE ut.user_id=$1 AND ut.theme_id=t.id)
		FROM themes t
		WHERE t.source='user' AND t.published=TRUE AND t.market_visible=TRUE
		ORDER BY t.published_at DESC NULLS LAST, t.created_at DESC, t.id ASC`, userID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var t Theme
		var raw []byte
		var owner, publishedAt *string
		var applied bool
		if err := rows.Scan(&t.ID, &t.Name, &t.Scheme, &raw, &t.Source, &owner, &t.AuthorName, &t.Published, &publishedAt, &t.MarketVisible, &t.CreatedAt, &t.UpdatedAt, &applied); err != nil {
			rows.Close()
			return out, err
		}
		if owner != nil {
			t.OwnerUserID = *owner
		}
		t.Tokens = Tokens{}
		_ = json.Unmarshal(raw, &t.Tokens)
		t.Tokens = fillTokenDefaults(t.Scheme, t.Tokens)
		item := toItem(t, userID, activeID, applied)
		out.Market = append(out.Market, item)
	}
	rows.Close()
	return out, rows.Err()
}

func CreateTheme(ctx context.Context, pool *pgxpool.Pool, userID, name, scheme string, tokens map[string]string) (Theme, error) {
	if err := EnsureBuiltinThemes(ctx, pool); err != nil {
		return Theme{}, err
	}
	name, scheme, normalized, err := ValidateTheme(name, scheme, tokens)
	if err != nil {
		return Theme{}, err
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return Theme{}, err
	}
	id := idgen.NewID("thm")
	now := idgen.NowISO()
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Theme{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO themes (id,name,scheme,tokens,source,owner_user_id,author_name,published,market_visible,created_at,updated_at)
		VALUES ($1,$2,$3,$4::jsonb,'user',$5,'',FALSE,TRUE,$6,$6)`, id, name, scheme, string(raw), userID, now); err != nil {
		return Theme{}, err
	}
	if err := setActiveTx(ctx, tx, userID, id); err != nil {
		return Theme{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Theme{}, err
	}
	return GetTheme(ctx, pool, id)
}

func UpdateTheme(ctx context.Context, pool *pgxpool.Pool, userID, id string, input UpdateInput) (Theme, error) {
	current, err := GetTheme(ctx, pool, id)
	if err != nil {
		return Theme{}, err
	}
	if current.Source == "builtin" {
		return Theme{}, ErrBuiltin
	}
	if current.Source != "user" || current.OwnerUserID != userID {
		return Theme{}, ErrForbidden
	}
	name := current.Name
	scheme := current.Scheme
	if input.Name != nil {
		name = *input.Name
	}
	if input.Scheme != nil {
		scheme = *input.Scheme
	}
	merged := cloneTokens(current.Tokens)
	if input.Tokens != nil {
		partial, err := ValidatePartialTokens(input.Tokens)
		if err != nil {
			return Theme{}, err
		}
		for k, v := range partial {
			merged[k] = v
		}
	}
	name, scheme, normalized, err := ValidateTheme(name, scheme, merged)
	if err != nil {
		return Theme{}, err
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return Theme{}, err
	}
	if _, err := pool.Exec(ctx, `UPDATE themes SET name=$1, scheme=$2, tokens=$3::jsonb, updated_at=$4 WHERE id=$5 AND owner_user_id=$6 AND source='user'`, name, scheme, string(raw), idgen.NowISO(), id, userID); err != nil {
		return Theme{}, err
	}
	return GetTheme(ctx, pool, id)
}

func cleanupOrphan(ctx context.Context, tx pgx.Tx, id string) error {
	_, err := tx.Exec(ctx, `DELETE FROM themes t
		WHERE t.id=$1 AND t.source<>'builtin' AND t.owner_user_id IS NULL
		  AND NOT EXISTS (SELECT 1 FROM user_themes ut WHERE ut.theme_id=t.id)`, id)
	return err
}

func DeleteMine(ctx context.Context, pool *pgxpool.Pool, userID, id string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var source string
	var owner *string
	err = tx.QueryRow(ctx, `SELECT source, owner_user_id FROM themes WHERE id=$1 FOR UPDATE`, id).Scan(&source, &owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if source == "builtin" {
		return ErrBuiltin
	}
	if owner == nil || *owner != userID {
		return ErrForbidden
	}
	if _, err := tx.Exec(ctx, `UPDATE themes SET owner_user_id=NULL, published=FALSE, published_at=NULL, updated_at=$1 WHERE id=$2`, idgen.NowISO(), id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM user_themes WHERE user_id=$1 AND theme_id=$2`, userID, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE user_theme_state SET active_theme_id=NULL, updated_at=$1 WHERE user_id=$2 AND active_theme_id=$3`, idgen.NowISO(), userID, id); err != nil {
		return err
	}
	if err := cleanupOrphan(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func ApplyTheme(ctx context.Context, pool *pgxpool.Pool, userID, id string) error {
	t, err := GetTheme(ctx, pool, id)
	if err != nil {
		return err
	}
	if !accessible(ctx, pool, userID, t) {
		return ErrForbidden
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if t.Source != "builtin" && t.OwnerUserID != userID {
		if _, err := tx.Exec(ctx, `INSERT INTO user_themes (user_id,theme_id,added_at) VALUES ($1,$2,$3)
			ON CONFLICT (user_id,theme_id) DO NOTHING`, userID, id, idgen.NowISO()); err != nil {
			return err
		}
	}
	if err := setActiveTx(ctx, tx, userID, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func RemoveAppliedTheme(ctx context.Context, pool *pgxpool.Pool, userID, id string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM user_themes WHERE user_id=$1 AND theme_id=$2`, userID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotApplied
	}
	var active *string
	_ = tx.QueryRow(ctx, `SELECT active_theme_id FROM user_theme_state WHERE user_id=$1`, userID).Scan(&active)
	if active != nil && *active == id {
		if _, err := tx.Exec(ctx, `UPDATE user_theme_state SET active_theme_id=NULL, updated_at=$1 WHERE user_id=$2`, idgen.NowISO(), userID); err != nil {
			return err
		}
	}
	if err := cleanupOrphan(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func PublishTheme(ctx context.Context, pool *pgxpool.Pool, userID, id, authorName string) error {
	authorName = strings.TrimSpace(authorName)
	if len([]rune(authorName)) > 40 {
		return errors.New("贡献者名称不能超过 40 个字符")
	}
	now := idgen.NowISO()
	tag, err := pool.Exec(ctx, `UPDATE themes SET published=TRUE, published_at=$1, author_name=$2, market_visible=TRUE, updated_at=$1
		WHERE id=$3 AND owner_user_id=$4 AND source='user'`, now, authorName, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrForbidden
	}
	return nil
}

func UnpublishTheme(ctx context.Context, pool *pgxpool.Pool, userID, id string) error {
	tag, err := pool.Exec(ctx, `UPDATE themes SET published=FALSE, published_at=NULL, updated_at=$1
		WHERE id=$2 AND owner_user_id=$3 AND source='user'`, idgen.NowISO(), id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrForbidden
	}
	return nil
}

// UnpublishThemeByAdmin 由管理员将他人发布的主题从主题市场下架。
// 只修改发布状态，不删除主题、不改归属，也不影响作者自己的主题与已安装用户的使用。
func UnpublishThemeByAdmin(ctx context.Context, pool *pgxpool.Pool, id string) error {
	var source string
	err := pool.QueryRow(ctx, `SELECT source FROM themes WHERE id=$1`, id).Scan(&source)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if source == "builtin" {
		return ErrBuiltin
	}
	tag, err := pool.Exec(ctx, `UPDATE themes SET published=FALSE, published_at=NULL, updated_at=$1
		WHERE id=$2 AND source='user'`, idgen.NowISO(), id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListForAgent 返回当前用户可编辑/查看的主题及 tokens，供主题工具查询。
func ListForAgent(ctx context.Context, pool *pgxpool.Pool, userID string) ([]Item, error) {
	payload, err := ListForUser(ctx, pool, userID)
	if err != nil {
		return nil, err
	}
	return payload.MyThemes, nil
}
