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
	// Version 是当前内容对应的版本；LatestVersion 是该主题的最新版本号。
	Version          int    `json:"version,omitempty"`
	LatestVersion    int    `json:"-"`
	VersionPublished string `json:"-"`
	VersionCreatedAt string `json:"-"`
}

// VersionInfo 是主题版本列表中的一项。
type VersionInfo struct {
	Version     int    `json:"version"`
	CreatedAt   string `json:"createdAt"`
	PublishedAt string `json:"publishedAt,omitempty"`
	Public      bool   `json:"public"`
	Current     bool   `json:"current"`
}

type Item struct {
	ID               string        `json:"id"`
	Name             string        `json:"name"`
	Scheme           string        `json:"scheme"`
	Tokens           Tokens        `json:"tokens"`
	Source           string        `json:"source"`
	Builtin          bool          `json:"builtin"`
	Owned            bool          `json:"owned"`
	Applied          bool          `json:"applied"`
	Active           bool          `json:"active"`
	Published        bool          `json:"published"`
	AuthorName       string        `json:"authorName"`
	CreatedAt        string        `json:"createdAt"`
	UpdatedAt        string        `json:"updatedAt"`
	Version          int           `json:"version"`
	InstalledVersion int           `json:"installedVersion,omitempty"`
	ViewedVersion    int           `json:"viewedVersion,omitempty"`
	Versions         []VersionInfo `json:"versions,omitempty"`
}

type Payload struct {
	MyThemes      []Item `json:"myThemes"`
	Market        []Item `json:"market"`
	ActiveThemeID string `json:"activeThemeId"`
	ActiveTheme   Item   `json:"activeTheme"`
	ActiveVersion int    `json:"activeVersion"`
}

type UpdateInput struct {
	Name   *string
	Scheme *string
	Tokens map[string]string
}

const themeColumns = `id, name, scheme, tokens, source, owner_user_id, author_name, published, published_at, market_visible, created_at, updated_at, current_version`

func decodeTokens(raw []byte, scheme string) Tokens {
	tokens := Tokens{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &tokens)
	}
	return fillTokenDefaults(scheme, tokens)
}

func scanTheme(row interface{ Scan(...any) error }) (Theme, error) {
	var t Theme
	var raw []byte
	var owner, publishedAt *string
	err := row.Scan(&t.ID, &t.Name, &t.Scheme, &raw, &t.Source, &owner, &t.AuthorName, &t.Published, &publishedAt, &t.MarketVisible, &t.CreatedAt, &t.UpdatedAt, &t.LatestVersion)
	if err != nil {
		return Theme{}, err
	}
	if t.LatestVersion <= 0 {
		t.LatestVersion = 1
	}
	t.Version = t.LatestVersion
	t.Tokens = decodeTokens(raw, t.Scheme)
	if owner != nil {
		t.OwnerUserID = *owner
	}
	if publishedAt != nil {
		t.PublishedAt = *publishedAt
		t.VersionPublished = *publishedAt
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
			INSERT INTO themes (id,name,scheme,tokens,source,owner_user_id,author_name,published,market_visible,current_version,created_at,updated_at)
			VALUES ($1,$2,$3,$4::jsonb,'builtin',NULL,'',FALSE,FALSE,1,$5,$5)
			ON CONFLICT (id) DO UPDATE SET name=EXCLUDED.name, scheme=EXCLUDED.scheme, tokens=EXCLUDED.tokens, source='builtin', current_version=1, updated_at=EXCLUDED.updated_at`,
			theme.ID, theme.Name, theme.Scheme, string(raw), now); err != nil {
			return err
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO theme_versions (theme_id,version,name,scheme,tokens,published_at,created_at)
			VALUES ($1,1,$2,$3,$4::jsonb,NULL,$5)
			ON CONFLICT (theme_id,version) DO UPDATE SET name=EXCLUDED.name, scheme=EXCLUDED.scheme, tokens=EXCLUDED.tokens`,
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

// getThemeVersion 读取指定版本的完整内容；version<=0 时使用最新版本，版本记录缺失但等于最新版时回退到实体最新内容。
func getThemeVersion(ctx context.Context, pool *pgxpool.Pool, entity Theme, version int) (Theme, error) {
	if version <= 0 {
		version = entity.LatestVersion
	}
	var name, scheme, created string
	var raw []byte
	var publishedAt *string
	err := pool.QueryRow(ctx, `SELECT name, scheme, tokens, created_at, published_at FROM theme_versions WHERE theme_id=$1 AND version=$2`, entity.ID, version).
		Scan(&name, &scheme, &raw, &created, &publishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		if version != entity.LatestVersion {
			return Theme{}, ErrNotFound
		}
		t := entity
		t.Version = version
		t.VersionCreatedAt = entity.UpdatedAt
		return t, nil
	}
	if err != nil {
		return Theme{}, err
	}
	t := entity
	t.Name = name
	t.Scheme = scheme
	t.Tokens = decodeTokens(raw, scheme)
	t.Version = version
	t.VersionCreatedAt = created
	t.VersionPublished = ""
	if publishedAt != nil {
		t.VersionPublished = *publishedAt
	}
	return t, nil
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
	_, ok := userThemeVersion(ctx, q, userID, t.ID)
	return ok
}

type themeQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func userThemeVersion(ctx context.Context, q themeQuerier, userID, themeID string) (int, bool) {
	var version int
	err := q.QueryRow(ctx, `SELECT version FROM user_themes WHERE user_id=$1 AND theme_id=$2`, userID, themeID).Scan(&version)
	if err != nil || version <= 0 {
		return 0, false
	}
	return version, true
}

func getActiveState(ctx context.Context, pool *pgxpool.Pool, userID string) (string, int) {
	var id *string
	var version int
	_ = pool.QueryRow(ctx, `SELECT active_theme_id, active_version FROM user_theme_state WHERE user_id=$1`, userID).Scan(&id, &version)
	if id == nil || strings.TrimSpace(*id) == "" {
		return BuiltinDefaultID, 1
	}
	if version <= 0 {
		version = 1
	}
	return *id, version
}

func setActiveTx(ctx context.Context, tx pgx.Tx, userID, themeID string, version int) error {
	now := idgen.NowISO()
	if version <= 0 {
		version = 1
	}
	_, err := tx.Exec(ctx, `INSERT INTO user_theme_state (user_id,active_theme_id,active_version,updated_at) VALUES ($1,$2,$3,$4)
		ON CONFLICT (user_id) DO UPDATE SET active_theme_id=EXCLUDED.active_theme_id, active_version=EXCLUDED.active_version, updated_at=EXCLUDED.updated_at`,
		userID, themeID, version, now)
	return err
}

// canAccessThemeVersion 判断用户是否可使用/查看某个具体版本：
// 内置与作者可访问任意版本；普通用户只能使用公开版本（published_at 非空），
// 且所属主题公开可见或用户此前已经安装（下架后仍可切换历史公开版本）。
func canAccessThemeVersion(entity Theme, userID string, content Theme, hasApplied bool) bool {
	if entity.Source == "builtin" || entity.OwnerUserID == userID {
		return true
	}
	if content.VersionPublished == "" {
		return false
	}
	if entity.Source == "user" && entity.Published && entity.MarketVisible {
		return true
	}
	return hasApplied
}

func GetActiveTheme(ctx context.Context, pool *pgxpool.Pool, userID string) (Theme, error) {
	if err := EnsureBuiltinThemes(ctx, pool); err != nil {
		return Theme{}, err
	}
	activeID, activeVersion := getActiveState(ctx, pool, userID)
	fallback := func() (Theme, error) {
		entity, err := GetTheme(ctx, pool, BuiltinDefaultID)
		if err != nil {
			return Theme{}, err
		}
		return getThemeVersion(ctx, pool, entity, 1)
	}
	entity, err := GetTheme(ctx, pool, activeID)
	if err != nil {
		return fallback()
	}
	if !accessible(ctx, pool, userID, entity) {
		return fallback()
	}
	_, hasApplied := userThemeVersion(ctx, pool, userID, entity.ID)
	content, err := getThemeVersion(ctx, pool, entity, activeVersion)
	if err != nil {
		return fallback()
	}
	if !canAccessThemeVersion(entity, userID, content, hasApplied) {
		return fallback()
	}
	return content, nil
}

func itemFromTheme(t Theme, userID, activeID string, installedVersion int, hasApplied bool) Item {
	applied := t.Source == "builtin" || (t.Source == "user" && t.OwnerUserID == userID) || hasApplied
	return Item{
		ID: t.ID, Name: t.Name, Scheme: t.Scheme, Tokens: t.Tokens, Source: t.Source,
		Builtin: t.Source == "builtin", Owned: t.Source == "user" && t.OwnerUserID == userID,
		Applied: applied, Active: t.ID == activeID, Published: t.Published, AuthorName: t.AuthorName,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
		Version: t.LatestVersion, InstalledVersion: installedVersion, ViewedVersion: t.Version,
	}
}

func ListForUser(ctx context.Context, pool *pgxpool.Pool, userID string) (Payload, error) {
	out := Payload{MyThemes: []Item{}, Market: []Item{}}
	if err := EnsureBuiltinThemes(ctx, pool); err != nil {
		return out, err
	}
	activeID, activeVersion := getActiveState(ctx, pool, userID)
	active, err := GetActiveTheme(ctx, pool, userID)
	if err != nil {
		return out, err
	}
	out.ActiveThemeID = active.ID
	out.ActiveVersion = active.Version
	activeItem := itemFromTheme(active, userID, active.ID, active.Version, true)
	activeItem.Active = true
	activeItem.Applied = true
	activeItem.ViewedVersion = active.Version
	out.ActiveTheme = activeItem

	// 我的主题（含内置、自建、已安装）
	rows, err := pool.Query(ctx, `SELECT t.id, t.name, t.scheme, t.tokens, t.source, t.owner_user_id, t.author_name, t.published, t.published_at, t.market_visible,
			t.created_at, t.updated_at, t.current_version, COALESCE(ut.version,0), (ut.user_id IS NOT NULL)
		FROM themes t
		LEFT JOIN user_themes ut ON ut.theme_id=t.id AND ut.user_id=$1
		WHERE t.source='builtin' OR t.owner_user_id=$1 OR ut.user_id IS NOT NULL
		ORDER BY CASE t.id WHEN $2 THEN 0 WHEN $3 THEN 1 WHEN $4 THEN 2 ELSE 3 END, t.created_at ASC, t.id ASC`,
		userID, BuiltinDefaultID, BuiltinLightID, BuiltinDarkID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var entity Theme
		var raw []byte
		var owner, publishedAt *string
		var installedVersion int
		var hasApplied bool
		if err := rows.Scan(&entity.ID, &entity.Name, &entity.Scheme, &raw, &entity.Source, &owner, &entity.AuthorName, &entity.Published, &publishedAt, &entity.MarketVisible,
			&entity.CreatedAt, &entity.UpdatedAt, &entity.LatestVersion, &installedVersion, &hasApplied); err != nil {
			rows.Close()
			return out, err
		}
		if entity.LatestVersion <= 0 {
			entity.LatestVersion = 1
		}
		if owner != nil {
			entity.OwnerUserID = *owner
		}
		if publishedAt != nil {
			entity.PublishedAt = *publishedAt
		}
		entity.Tokens = decodeTokens(raw, entity.Scheme)
		entity.Version = entity.LatestVersion
		entity.VersionPublished = entity.PublishedAt
		owned := entity.Source == "user" && entity.OwnerUserID == userID
		displayVersion := entity.LatestVersion
		if entity.ID == activeID && activeVersion > 0 {
			displayVersion = activeVersion
		} else if hasApplied && installedVersion > 0 {
			displayVersion = installedVersion
		}
		content := entity
		if displayVersion != entity.LatestVersion {
			if loaded, loadErr := getThemeVersion(ctx, pool, entity, displayVersion); loadErr == nil {
				content = loaded
			}
		}
		installedForItem := installedVersion
		if !hasApplied {
			if entity.ID == activeID && activeVersion > 0 {
				installedForItem = activeVersion
			} else if owned {
				installedForItem = entity.LatestVersion
			} else if entity.Source == "builtin" {
				installedForItem = 1
			}
		}
		out.MyThemes = append(out.MyThemes, itemFromTheme(content, userID, activeID, installedForItem, hasApplied))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	// 主题市场：展示最新已发布版本
	rows, err = pool.Query(ctx, `SELECT t.id, t.name, t.scheme, t.tokens, t.source, t.owner_user_id, t.author_name, t.published, t.published_at, t.market_visible,
			t.created_at, t.updated_at, t.current_version, COALESCE(ut.version,0), (ut.user_id IS NOT NULL)
		FROM themes t
		LEFT JOIN user_themes ut ON ut.theme_id=t.id AND ut.user_id=$1
		WHERE t.source='user' AND t.published=TRUE AND t.market_visible=TRUE
		ORDER BY t.published_at DESC NULLS LAST, t.created_at DESC, t.id ASC`, userID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var entity Theme
		var raw []byte
		var owner, publishedAt *string
		var installedVersion int
		var hasApplied bool
		if err := rows.Scan(&entity.ID, &entity.Name, &entity.Scheme, &raw, &entity.Source, &owner, &entity.AuthorName, &entity.Published, &publishedAt, &entity.MarketVisible,
			&entity.CreatedAt, &entity.UpdatedAt, &entity.LatestVersion, &installedVersion, &hasApplied); err != nil {
			rows.Close()
			return out, err
		}
		if entity.LatestVersion <= 0 {
			entity.LatestVersion = 1
		}
		if owner != nil {
			entity.OwnerUserID = *owner
		}
		if publishedAt != nil {
			entity.PublishedAt = *publishedAt
		}
		entity.Tokens = decodeTokens(raw, entity.Scheme)
		entity.Version = entity.LatestVersion
		entity.VersionPublished = entity.PublishedAt
		out.Market = append(out.Market, itemFromTheme(entity, userID, activeID, installedVersion, hasApplied))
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
	if _, err := tx.Exec(ctx, `INSERT INTO themes (id,name,scheme,tokens,source,owner_user_id,author_name,published,market_visible,current_version,created_at,updated_at)
		VALUES ($1,$2,$3,$4::jsonb,'user',$5,'',FALSE,TRUE,1,$6,$6)`, id, name, scheme, string(raw), userID, now); err != nil {
		return Theme{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO theme_versions (theme_id,version,name,scheme,tokens,published_at,created_at)
		VALUES ($1,1,$2,$3,$4::jsonb,NULL,$5)`, id, name, scheme, string(raw), now); err != nil {
		return Theme{}, err
	}
	if err := setActiveTx(ctx, tx, userID, id, 1); err != nil {
		return Theme{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Theme{}, err
	}
	return GetTheme(ctx, pool, id)
}

func UpdateTheme(ctx context.Context, pool *pgxpool.Pool, userID, id string, input UpdateInput) (Theme, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Theme{}, err
	}
	defer tx.Rollback(ctx)
	current, err := scanTheme(tx.QueryRow(ctx, `SELECT `+themeColumns+` FROM themes WHERE id=$1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Theme{}, ErrNotFound
	}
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
	now := idgen.NowISO()
	nextVersion := current.LatestVersion + 1
	if nextVersion < 1 {
		nextVersion = 1
	}
	var publishedAt any = nil
	if current.Published {
		publishedAt = now
	}
	if _, err := tx.Exec(ctx, `UPDATE themes SET name=$1, scheme=$2, tokens=$3::jsonb, current_version=$4, updated_at=$5 WHERE id=$6 AND owner_user_id=$7 AND source='user'`,
		name, scheme, string(raw), nextVersion, now, id, userID); err != nil {
		return Theme{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO theme_versions (theme_id,version,name,scheme,tokens,published_at,created_at)
		VALUES ($1,$2,$3,$4,$5::jsonb,$6,$7)`, id, nextVersion, name, scheme, string(raw), publishedAt, now); err != nil {
		return Theme{}, err
	}
	// 作者自己使用中的主题跟随新版本；其他用户的版本保持不变。
	if _, err := tx.Exec(ctx, `UPDATE user_theme_state SET active_version=$1, updated_at=$2 WHERE user_id=$3 AND active_theme_id=$4`, nextVersion, now, userID, id); err != nil {
		return Theme{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE user_themes SET version=$1 WHERE user_id=$2 AND theme_id=$3`, nextVersion, userID, id); err != nil {
		return Theme{}, err
	}
	if err := tx.Commit(ctx); err != nil {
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
	if _, err := tx.Exec(ctx, `UPDATE user_theme_state SET active_theme_id=NULL, active_version=1, updated_at=$1 WHERE user_id=$2 AND active_theme_id=$3`, idgen.NowISO(), userID, id); err != nil {
		return err
	}
	if err := cleanupOrphan(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func ApplyTheme(ctx context.Context, pool *pgxpool.Pool, userID, id string, version int) error {
	entity, err := GetTheme(ctx, pool, id)
	if err != nil {
		return err
	}
	if !accessible(ctx, pool, userID, entity) {
		return ErrForbidden
	}
	installedVersion, hasApplied := userThemeVersion(ctx, pool, userID, id)
	target := version
	if target <= 0 {
		switch {
		case entity.Source == "builtin":
			target = 1
		case hasApplied && installedVersion > 0:
			target = installedVersion
		case entity.Source == "user" && entity.OwnerUserID == userID:
			target = entity.LatestVersion
		default:
			if err := pool.QueryRow(ctx, `SELECT COALESCE(MAX(version),0) FROM theme_versions WHERE theme_id=$1 AND published_at IS NOT NULL`, id).Scan(&target); err != nil {
				return err
			}
			if target <= 0 {
				target = entity.LatestVersion
			}
		}
	}
	content, err := getThemeVersion(ctx, pool, entity, target)
	if err != nil {
		return ErrNotFound
	}
	if !canAccessThemeVersion(entity, userID, content, hasApplied) {
		return ErrForbidden
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if entity.Source != "builtin" {
		if _, err := tx.Exec(ctx, `INSERT INTO user_themes (user_id,theme_id,version,added_at) VALUES ($1,$2,$3,$4)
			ON CONFLICT (user_id,theme_id) DO UPDATE SET version=EXCLUDED.version`, userID, id, target, idgen.NowISO()); err != nil {
			return err
		}
	}
	if err := setActiveTx(ctx, tx, userID, id, target); err != nil {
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
		if _, err := tx.Exec(ctx, `UPDATE user_theme_state SET active_theme_id=NULL, active_version=1, updated_at=$1 WHERE user_id=$2`, idgen.NowISO(), userID); err != nil {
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
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var latest int
	err = tx.QueryRow(ctx, `SELECT current_version FROM themes WHERE id=$1 AND owner_user_id=$2 AND source='user' FOR UPDATE`, id, userID).Scan(&latest)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE themes SET published=TRUE, published_at=$1, author_name=$2, market_visible=TRUE, updated_at=$1 WHERE id=$3`, now, authorName, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE theme_versions SET published_at=COALESCE(published_at,$1) WHERE theme_id=$2 AND version=$3`, now, id, latest); err != nil {
		return err
	}
	return tx.Commit(ctx)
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

// GetThemeDetail 返回指定主题的版本详情与可见版本列表；version<=0 时优先显示用户当前选用版本，否则最新版本。
func GetThemeDetail(ctx context.Context, pool *pgxpool.Pool, userID, id string, version int) (Item, []VersionInfo, error) {
	entity, err := GetTheme(ctx, pool, id)
	if err != nil {
		return Item{}, nil, err
	}
	if !accessible(ctx, pool, userID, entity) {
		return Item{}, nil, ErrForbidden
	}
	installedVersion, hasApplied := userThemeVersion(ctx, pool, userID, id)
	activeID, activeVersion := getActiveState(ctx, pool, userID)
	target := version
	if target <= 0 {
		if activeID == id && activeVersion > 0 {
			target = activeVersion
		} else if hasApplied && installedVersion > 0 {
			target = installedVersion
		} else {
			target = entity.LatestVersion
		}
	}
	content, err := getThemeVersion(ctx, pool, entity, target)
	if err != nil {
		return Item{}, nil, ErrNotFound
	}
	if !canAccessThemeVersion(entity, userID, content, hasApplied) {
		return Item{}, nil, ErrForbidden
	}
	installedForItem := installedVersion
	if activeID == id && activeVersion > 0 {
		installedForItem = activeVersion
	} else if !hasApplied {
		if entity.Source == "user" && entity.OwnerUserID == userID {
			installedForItem = entity.LatestVersion
		} else if entity.Source == "builtin" {
			installedForItem = 1
		}
	}
	item := itemFromTheme(content, userID, activeID, installedForItem, hasApplied)
	item.CreatedAt = entity.CreatedAt
	item.UpdatedAt = entity.UpdatedAt

	rows, err := pool.Query(ctx, `SELECT version, created_at, COALESCE(published_at,'') FROM theme_versions WHERE theme_id=$1 ORDER BY version DESC`, id)
	if err != nil {
		return Item{}, nil, err
	}
	defer rows.Close()
	versions := []VersionInfo{}
	owned := entity.Source == "user" && entity.OwnerUserID == userID
	for rows.Next() {
		var vi VersionInfo
		if err := rows.Scan(&vi.Version, &vi.CreatedAt, &vi.PublishedAt); err != nil {
			return Item{}, nil, err
		}
		vi.Public = entity.Source != "user" || vi.PublishedAt != ""
		if entity.Source == "user" && !owned && !vi.Public {
			continue
		}
		vi.Current = vi.Version == entity.LatestVersion
		versions = append(versions, vi)
	}
	if err := rows.Err(); err != nil {
		return Item{}, nil, err
	}
	return item, versions, nil
}

// ListForAgent 返回当前用户可编辑/查看的主题及 tokens，供主题工具查询。
func ListForAgent(ctx context.Context, pool *pgxpool.Pool, userID string) ([]Item, error) {
	payload, err := ListForUser(ctx, pool, userID)
	if err != nil {
		return nil, err
	}
	return payload.MyThemes, nil
}
