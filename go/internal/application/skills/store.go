package skills

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"chatlite/internal/platform/idgen"
)

const (
	MaxNameLen         = 50
	MaxDescriptionLen  = 500
	MaxInstructionsLen = 8000
	MaxAuthorLen       = 40
)

var (
	ErrNotFound        = errors.New("技能不存在")
	ErrForbidden       = errors.New("无权操作该技能")
	ErrBuiltin         = errors.New("内置技能不能删除")
	ErrBuiltinDisabled = errors.New("内置技能不可停用")
	ErrNameTaken       = errors.New("技能名称已存在")
	ErrNotInstall      = errors.New("技能未安装")
)

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,49}$`)

// Skill 是全局唯一一份的技能定义。
type Skill struct {
	ID            string
	Name          string
	Description   string
	Instructions  string
	Source        string // builtin | github | user
	OwnerUserID   string
	AuthorName    string
	Published     bool
	PublishedAt   string
	MarketVisible bool
	GitHubRepo    string
	GitHubStars   int
	SortOrder     int
	CreatedAt     string
	UpdatedAt     string
	Version       int
	PublishedAtV  string
}

// Ref 是保存在消息/上下文里的技能引用（只有转义后的 id 与展示用名称）。
type Ref struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Version int    `json:"version,omitempty"`
}

// VersionInfo 是技能版本列表中的一项。
type VersionInfo struct {
	Version     int    `json:"version"`
	CreatedAt   string `json:"createdAt"`
	PublishedAt string `json:"publishedAt,omitempty"`
	Public      bool   `json:"public"`
	Current     bool   `json:"current"`
}

// Item 是返回给前端的合并视图。
type Item struct {
	ID               string        `json:"id"`
	Name             string        `json:"name"`
	Description      string        `json:"description"`
	Instructions     string        `json:"instructions,omitempty"`
	Source           string        `json:"source"`
	Builtin          bool          `json:"builtin"`
	Owned            bool          `json:"owned"`
	Installed        bool          `json:"installed"`
	Enabled          bool          `json:"enabled"`
	Published        bool          `json:"published"`
	MarketVisible    bool          `json:"marketVisible,omitempty"`
	AuthorName       string        `json:"authorName"`
	GitHubRepo       string        `json:"githubRepo,omitempty"`
	GitHubStars      int           `json:"githubStars,omitempty"`
	CreatedAt        string        `json:"createdAt"`
	UpdatedAt        string        `json:"updatedAt"`
	InstalledAt      string        `json:"installedAt,omitempty"`
	UsageCount       int64         `json:"usageCount"`
	Version          int           `json:"version"`
	InstalledVersion int           `json:"installedVersion,omitempty"`
	ViewedVersion    int           `json:"viewedVersion,omitempty"`
	Versions         []VersionInfo `json:"versions,omitempty"`
}

type Payload struct {
	MarketGitHub      []Item `json:"marketGithub"`
	MarketContributed []Item `json:"marketContributed"`
	Installed         []Item `json:"installed"`
	Mine              []Item `json:"mine"`
}

type CatalogItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

func normalizeName(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

// ValidateFields 校验技能三段文本；description 与 instructions 可为空。
func ValidateFields(name, description, instructions string) (string, string, string, error) {
	name = normalizeName(name)
	description = strings.TrimSpace(description)
	instructions = strings.TrimSpace(instructions)
	if name == "" {
		return "", "", "", errors.New("技能名称不能为空")
	}
	if !nameRE.MatchString(name) {
		return "", "", "", errors.New("技能名称仅支持小写字母、数字和连字符（-），需以字母或数字开头，最长 50 个字符")
	}
	if utf8.RuneCountInString(description) > MaxDescriptionLen {
		return "", "", "", fmt.Errorf("描述不能超过 %d 个字符", MaxDescriptionLen)
	}
	if utf8.RuneCountInString(instructions) > MaxInstructionsLen {
		return "", "", "", fmt.Errorf("指令不能超过 %d 个字符", MaxInstructionsLen)
	}
	return name, description, instructions, nil
}

// EnsureBuiltinCreator 写入或更新内置的“创建技能”与“创建主题”技能。内容随代码发布更新。
func EnsureBuiltinCreator(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return nil
	}
	now := idgen.NowISO()
	builtins := []struct {
		id, name, description, instructions string
	}{
		{BuiltinCreatorID, CreatorName, CreatorDescription, CreatorInstructions},
		{BuiltinThemeCreatorID, ThemeCreatorName, ThemeCreatorDescription, ThemeCreatorInstructions},
	}
	for _, item := range builtins {
		if _, err := pool.Exec(ctx, `
			INSERT INTO skills (id,name,description,instructions,source,owner_user_id,author_name,published,market_visible,current_version,created_at,updated_at)
			VALUES ($1,$2,$3,$4,'builtin',NULL,'',FALSE,FALSE,1,$5,$5)
			ON CONFLICT (id) DO UPDATE SET name=EXCLUDED.name, description=EXCLUDED.description, instructions=EXCLUDED.instructions, source='builtin', current_version=1, updated_at=EXCLUDED.updated_at`,
			item.id, item.name, item.description, item.instructions, now); err != nil {
			return err
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO skill_versions (skill_id,version,name,description,instructions,published_at,created_at)
			VALUES ($1,1,$2,$3,$4,NULL,$5)
			ON CONFLICT (skill_id,version) DO UPDATE SET name=EXCLUDED.name, description=EXCLUDED.description, instructions=EXCLUDED.instructions`,
			item.id, item.name, item.description, item.instructions, now); err != nil {
			return err
		}
	}
	return nil
}

// EnsureUserBuiltins 为老用户补齐默认安装的内置技能（不覆盖已有的启用状态）。
func EnsureUserBuiltins(ctx context.Context, pool *pgxpool.Pool, userID string) error {
	if pool == nil || strings.TrimSpace(userID) == "" {
		return nil
	}
	if err := EnsureBuiltinCreator(ctx, pool); err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO user_skills (user_id,skill_id,version,enabled,installed_at)
		SELECT $1, s.id, COALESCE(s.current_version,1), TRUE, $2 FROM skills s WHERE s.source='builtin'
		ON CONFLICT (user_id,skill_id) DO NOTHING`, userID, idgen.NowISO()); err != nil {
		return err
	}
	// Built-in skills are always installed and enabled; never allow them to stay disabled.
	_, err := pool.Exec(ctx, `
		UPDATE user_skills us SET enabled=TRUE
		FROM skills s
		WHERE us.skill_id=s.id AND us.user_id=$1 AND s.source='builtin' AND us.enabled=FALSE`, userID)
	return err
}

func scanSkill(row interface{ Scan(...any) error }) (Skill, error) {
	var s Skill
	var owner, author, publishedAt *string
	err := row.Scan(&s.ID, &s.Name, &s.Description, &s.Instructions, &s.Source, &owner, &author, &s.Published, &publishedAt, &s.MarketVisible, &s.GitHubRepo, &s.GitHubStars, &s.SortOrder, &s.CreatedAt, &s.UpdatedAt, &s.Version)
	if s.Version <= 0 {
		s.Version = 1
	}
	if owner != nil {
		s.OwnerUserID = *owner
	}
	if author != nil {
		s.AuthorName = *author
	}
	if publishedAt != nil {
		s.PublishedAt = *publishedAt
	}
	return s, err
}

const skillColumns = `id, name, description, instructions, source, owner_user_id, author_name, published, published_at, market_visible, COALESCE(github_repo,''), COALESCE(github_stars,0), sort_order, created_at, updated_at, current_version`
const skillColumnsAliased = `s.id, s.name, s.description, s.instructions, s.source, s.owner_user_id, s.author_name, s.published, s.published_at, s.market_visible, COALESCE(s.github_repo,''), COALESCE(s.github_stars,0), s.sort_order, s.created_at, s.updated_at, s.current_version`

// GetByID 读取全局技能定义（不做用户鉴权，仅限服务端内部使用）。
func GetByID(ctx context.Context, pool *pgxpool.Pool, id string) (Skill, error) {
	if pool == nil || strings.TrimSpace(id) == "" {
		return Skill{}, ErrNotFound
	}
	row := pool.QueryRow(ctx, `SELECT `+skillColumns+` FROM skills WHERE id=$1`, id)
	s, err := scanSkill(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Skill{}, ErrNotFound
	}
	return s, err
}

// GetMany 批量读取技能定义，返回存在的技能；不存在的 id 不会出现在结果里。
func GetMany(ctx context.Context, pool *pgxpool.Pool, ids []string) (map[string]Skill, error) {
	out := map[string]Skill{}
	if pool == nil || len(ids) == 0 {
		return out, nil
	}
	rows, err := pool.Query(ctx, `SELECT `+skillColumns+` FROM skills WHERE id=ANY($1)`, ids)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		s, err := scanSkill(rows)
		if err != nil {
			return out, err
		}
		out[s.ID] = s
	}
	return out, rows.Err()
}

// GetVersion 读取指定版本的技能定义；version<=0 时返回当前最新版本。
func GetVersion(ctx context.Context, pool *pgxpool.Pool, id string, version int) (Skill, error) {
	if pool == nil || strings.TrimSpace(id) == "" {
		return Skill{}, ErrNotFound
	}
	if version <= 0 {
		return GetByID(ctx, pool, id)
	}
	row := pool.QueryRow(ctx, `SELECT s.id, v.name, v.description, v.instructions, s.source, s.owner_user_id, s.author_name,
			s.published, s.published_at, s.market_visible, COALESCE(s.github_repo,''), COALESCE(s.github_stars,0), s.sort_order,
			v.created_at, s.updated_at, v.version
		FROM skills s JOIN skill_versions v ON v.skill_id=s.id AND v.version=$2
		WHERE s.id=$1`, id, version)
	s, err := scanSkill(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Skill{}, ErrNotFound
	}
	return s, err
}

// GetVersionedMany 按 id+version 精确读取技能版本；key 使用 SkillKey。
func GetVersionedMany(ctx context.Context, pool *pgxpool.Pool, pairs map[string]int) (map[string]Skill, error) {
	out := map[string]Skill{}
	for id, version := range pairs {
		skill, err := GetVersion(ctx, pool, id, version)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return out, err
		}
		key := id
		if version > 0 {
			key = fmt.Sprintf("%s@%d", id, version)
		}
		out[key] = skill
	}
	return out, nil
}

// GetInstalledEnabledForLoad 返回用户已安装且启用的技能，供 load_skill 与输入框校验使用。
func GetInstalledEnabledForLoad(ctx context.Context, pool *pgxpool.Pool, userID, id string) (Skill, error) {
	if pool == nil || strings.TrimSpace(id) == "" {
		return Skill{}, ErrNotFound
	}
	row := pool.QueryRow(ctx, `SELECT s.id, v.name, v.description, v.instructions, s.source, s.owner_user_id, s.author_name, s.published, s.published_at, s.market_visible,
			COALESCE(s.github_repo,''), COALESCE(s.github_stars,0), s.sort_order, v.created_at, s.updated_at, v.version
		FROM skills s
		JOIN user_skills us ON us.skill_id=s.id
		JOIN skill_versions v ON v.skill_id=s.id AND v.version=us.version
		WHERE s.id=$1 AND us.user_id=$2 AND us.enabled=TRUE`, id, userID)
	s, err := scanSkill(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Skill{}, ErrNotFound
	}
	return s, err
}

// InstalledEnabled 返回用户已安装且启用的技能 id 集合。
func InstalledEnabled(ctx context.Context, pool *pgxpool.Pool, userID string) (map[string]bool, error) {
	out := map[string]bool{}
	if pool == nil || userID == "" {
		return out, nil
	}
	rows, err := pool.Query(ctx, `SELECT skill_id FROM user_skills WHERE user_id=$1 AND enabled=TRUE`, userID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return out, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// Catalog 返回用户已安装且启用的技能目录（渐进式披露只给名称、描述与 id）。
func Catalog(ctx context.Context, pool *pgxpool.Pool, userID string) ([]CatalogItem, error) {
	if err := EnsureUserBuiltins(ctx, pool, userID); err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, `SELECT s.id, v.name, v.description
		FROM user_skills us
		JOIN skills s ON s.id=us.skill_id
		JOIN skill_versions v ON v.skill_id=s.id AND v.version=us.version
		WHERE us.user_id=$1 AND us.enabled=TRUE
		ORDER BY (s.source='builtin') DESC, v.name ASC, s.id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CatalogItem{}
	for rows.Next() {
		var item CatalogItem
		if err := rows.Scan(&item.ID, &item.Name, &item.Description); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ResolveInstalled 校验并返回用户已安装且启用的技能引用，保持传入顺序并去重。
func ResolveInstalled(ctx context.Context, pool *pgxpool.Pool, userID string, ids []string) ([]Ref, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	seen := map[string]bool{}
	clean := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		clean = append(clean, id)
	}
	if len(clean) == 0 {
		return nil, nil
	}
	rows, err := pool.Query(ctx, `SELECT s.id, v.name, us.version
		FROM user_skills us
		JOIN skills s ON s.id=us.skill_id
		JOIN skill_versions v ON v.skill_id=s.id AND v.version=us.version
		WHERE us.user_id=$1 AND us.enabled=TRUE AND s.id=ANY($2)`, userID, clean)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := map[string]Ref{}
	for rows.Next() {
		var ref Ref
		if err := rows.Scan(&ref.ID, &ref.Name, &ref.Version); err != nil {
			return nil, err
		}
		found[ref.ID] = ref
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Ref, 0, len(clean))
	for _, id := range clean {
		ref, ok := found[id]
		if !ok {
			return nil, fmt.Errorf("包含无效或未安装的技能")
		}
		out = append(out, ref)
	}
	return out, nil
}

// ResolveRefs 将消息里保存的技能引用解析为当前技能定义（含是否存在）。
func ResolveRefs(ctx context.Context, pool *pgxpool.Pool, refs []Ref) map[string]Skill {
	ids := make([]string, 0, len(refs))
	seen := map[string]bool{}
	for _, ref := range refs {
		if ref.ID == "" || seen[ref.ID] {
			continue
		}
		seen[ref.ID] = true
		ids = append(ids, ref.ID)
	}
	found, err := GetMany(ctx, pool, ids)
	if err != nil {
		return map[string]Skill{}
	}
	return found
}

func cleanupOrphan(ctx context.Context, tx pgx.Tx, id string) error {
	_, err := tx.Exec(ctx, `DELETE FROM skills s
		WHERE s.id=$1 AND s.source <> 'builtin' AND s.owner_user_id IS NULL
		  AND NOT EXISTS (SELECT 1 FROM user_skills us WHERE us.skill_id=s.id)`, id)
	return err
}

// CreateUserSkill 创建用户技能，自动安装并出现在「我的」。
func CreateUserSkill(ctx context.Context, pool *pgxpool.Pool, userID, name, description, instructions string) (Skill, error) {
	name, description, instructions, err := ValidateFields(name, description, instructions)
	if err != nil {
		return Skill{}, err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Skill{}, err
	}
	defer tx.Rollback(ctx)
	var exists int
	if err := tx.QueryRow(ctx, `SELECT 1 FROM skills WHERE owner_user_id=$1 AND name=$2 AND source='user' LIMIT 1`, userID, name).Scan(&exists); err == nil {
		return Skill{}, ErrNameTaken
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return Skill{}, err
	}
	id := idgen.NewID("usk")
	now := idgen.NowISO()
	if _, err := tx.Exec(ctx, `INSERT INTO skills (id,name,description,instructions,source,owner_user_id,author_name,published,market_visible,current_version,created_at,updated_at)
		VALUES ($1,$2,$3,$4,'user',$5,'',FALSE,TRUE,1,$6,$6)`, id, name, description, instructions, userID, now); err != nil {
		return Skill{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO skill_versions (skill_id,version,name,description,instructions,published_at,created_at)
		VALUES ($1,1,$2,$3,$4,NULL,$5)`, id, name, description, instructions, now); err != nil {
		return Skill{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO user_skills (user_id,skill_id,version,enabled,installed_at) VALUES ($1,$2,1,TRUE,$3)`, userID, id, now); err != nil {
		return Skill{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Skill{}, err
	}
	return GetByID(ctx, pool, id)
}

func UpdateUserSkill(ctx context.Context, pool *pgxpool.Pool, userID, id, name, description, instructions string) (Skill, error) {
	name, description, instructions, err := ValidateFields(name, description, instructions)
	if err != nil {
		return Skill{}, err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Skill{}, err
	}
	defer tx.Rollback(ctx)
	var source string
	var owner *string
	var published bool
	var currentVersion int
	var currentName string
	err = tx.QueryRow(ctx, `SELECT source, owner_user_id, published, current_version, name FROM skills WHERE id=$1 FOR UPDATE`, id).
		Scan(&source, &owner, &published, &currentVersion, &currentName)
	if errors.Is(err, pgx.ErrNoRows) {
		return Skill{}, ErrNotFound
	}
	if err != nil {
		return Skill{}, err
	}
	if source != "user" || owner == nil || *owner != userID {
		return Skill{}, ErrForbidden
	}
	if name != currentName {
		var exists int
		qerr := tx.QueryRow(ctx, `SELECT 1 FROM skills WHERE owner_user_id=$1 AND name=$2 AND source='user' AND id<>$3 LIMIT 1`, userID, name, id).Scan(&exists)
		if qerr == nil {
			return Skill{}, ErrNameTaken
		}
		if !errors.Is(qerr, pgx.ErrNoRows) {
			return Skill{}, qerr
		}
	}
	now := idgen.NowISO()
	nextVersion := currentVersion + 1
	var publishedAt any = nil
	if published {
		publishedAt = now
	}
	if _, err := tx.Exec(ctx, `UPDATE skills SET name=$1, description=$2, instructions=$3, current_version=$4, updated_at=$5 WHERE id=$6 AND owner_user_id=$7 AND source='user'`,
		name, description, instructions, nextVersion, now, id, userID); err != nil {
		return Skill{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO skill_versions (skill_id,version,name,description,instructions,published_at,created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, nextVersion, name, description, instructions, publishedAt, now); err != nil {
		return Skill{}, err
	}
	// 作者自己的安装引用跟随最新版本；其他用户仍然锁定自己选中的版本。
	if _, err := tx.Exec(ctx, `UPDATE user_skills SET version=$1 WHERE user_id=$2 AND skill_id=$3`, nextVersion, userID, id); err != nil {
		return Skill{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Skill{}, err
	}
	return GetByID(ctx, pool, id)
}

// DeleteMine 从「我的」删除：下架、取消自己的安装；若还有其他用户持有则全局保留，
// 直到没有任何用户持有或拥有者时才销毁（引用计数）。
func DeleteMine(ctx context.Context, pool *pgxpool.Pool, userID, id string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var source string
	var owner *string
	err = tx.QueryRow(ctx, `SELECT source, owner_user_id FROM skills WHERE id=$1 FOR UPDATE`, id).Scan(&source, &owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if source != "user" || owner == nil || *owner != userID {
		return ErrForbidden
	}
	if _, err := tx.Exec(ctx, `UPDATE skills SET owner_user_id=NULL, published=FALSE, published_at=NULL, updated_at=$1 WHERE id=$2`, idgen.NowISO(), id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM user_skills WHERE user_id=$1 AND skill_id=$2`, userID, id); err != nil {
		return err
	}
	if err := cleanupOrphan(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func Install(ctx context.Context, pool *pgxpool.Pool, userID, id string, version int) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var source string
	var owner *string
	var published, visible bool
	var currentVersion int
	err = tx.QueryRow(ctx, `SELECT source, owner_user_id, published, market_visible, current_version FROM skills WHERE id=$1 FOR UPDATE`, id).
		Scan(&source, &owner, &published, &visible, &currentVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	owned := owner != nil && *owner == userID
	available := source == "builtin" || source == "github" || owned || (source == "user" && published && visible)
	if !available || (source == "github" && !visible) {
		return ErrForbidden
	}
	var installedBefore bool
	_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM user_skills WHERE user_id=$1 AND skill_id=$2)`, userID, id).Scan(&installedBefore)
	target := version
	if target <= 0 {
		switch {
		case source == "builtin" || source == "github" || owned:
			target = currentVersion
		default:
			if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(version),0) FROM skill_versions WHERE skill_id=$1 AND published_at IS NOT NULL`, id).Scan(&target); err != nil {
				return err
			}
		}
	}
	if target <= 0 {
		return ErrNotFound
	}
	var versionPublishedAt *string
	err = tx.QueryRow(ctx, `SELECT published_at FROM skill_versions WHERE skill_id=$1 AND version=$2`, id, target).Scan(&versionPublishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !owned && source != "builtin" && source != "github" {
		allowed := versionPublishedAt != nil && (published && visible || installedBefore)
		if !allowed {
			return ErrForbidden
		}
	}
	now := idgen.NowISO()
	if _, err := tx.Exec(ctx, `INSERT INTO user_skills (user_id,skill_id,version,enabled,installed_at) VALUES ($1,$2,$3,TRUE,$4)
		ON CONFLICT (user_id,skill_id) DO UPDATE SET version=EXCLUDED.version, enabled=TRUE`, userID, id, target, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func Uninstall(ctx context.Context, pool *pgxpool.Pool, userID, id string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var source string
	err = tx.QueryRow(ctx, `SELECT source FROM skills WHERE id=$1 FOR UPDATE`, id).Scan(&source)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if source == "builtin" {
		return ErrBuiltin
	}
	tag, err := tx.Exec(ctx, `DELETE FROM user_skills WHERE user_id=$1 AND skill_id=$2`, userID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotInstall
	}
	if err := cleanupOrphan(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func SetEnabled(ctx context.Context, pool *pgxpool.Pool, userID, id string, enabled bool) error {
	var source string
	err := pool.QueryRow(ctx, `SELECT source FROM skills WHERE id=$1`, id).Scan(&source)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if source == "builtin" && !enabled {
		return ErrBuiltinDisabled
	}
	tag, err := pool.Exec(ctx, `UPDATE user_skills SET enabled=$1 WHERE user_id=$2 AND skill_id=$3`, enabled, userID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotInstall
	}
	return nil
}

func Publish(ctx context.Context, pool *pgxpool.Pool, userID, id, authorName string) error {
	authorName = strings.TrimSpace(authorName)
	if utf8.RuneCountInString(authorName) > MaxAuthorLen {
		return fmt.Errorf("贡献者名称不能超过 %d 个字符", MaxAuthorLen)
	}
	now := idgen.NowISO()
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var currentVersion int
	err = tx.QueryRow(ctx, `SELECT current_version FROM skills WHERE id=$1 AND owner_user_id=$2 AND source='user' FOR UPDATE`, id, userID).Scan(&currentVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE skills SET published=TRUE, published_at=$1, author_name=$2, market_visible=TRUE, updated_at=$1 WHERE id=$3`,
		now, authorName, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE skill_versions SET published_at=COALESCE(published_at,$1) WHERE skill_id=$2 AND version=$3`, now, id, currentVersion); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func Unpublish(ctx context.Context, pool *pgxpool.Pool, userID, id string) error {
	tag, err := pool.Exec(ctx, `UPDATE skills SET published=FALSE, published_at=NULL, updated_at=$1
		WHERE id=$2 AND owner_user_id=$3 AND source='user'`, idgen.NowISO(), id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrForbidden
	}
	return nil
}

// UnpublishByAdmin 由管理员将他人发布的技能从技能市场下架。
// 只修改发布状态，不删除技能、不解除作者或用户的安装引用。
func UnpublishByAdmin(ctx context.Context, pool *pgxpool.Pool, id string) error {
	var source string
	err := pool.QueryRow(ctx, `SELECT source FROM skills WHERE id=$1`, id).Scan(&source)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if source == "builtin" {
		return ErrBuiltin
	}
	if source != "user" {
		return ErrForbidden
	}
	tag, err := pool.Exec(ctx, `UPDATE skills SET published=FALSE, published_at=NULL, updated_at=$1
		WHERE id=$2 AND source='user'`, idgen.NowISO(), id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListForUser 汇总市场、已安装、我的三个视图。
func ListForUser(ctx context.Context, pool *pgxpool.Pool, userID string) (Payload, error) {
	out := Payload{MarketGitHub: []Item{}, MarketContributed: []Item{}, Installed: []Item{}, Mine: []Item{}}
	if err := EnsureUserBuiltins(ctx, pool, userID); err != nil {
		return out, err
	}
	// 已安装：名称与描述显示用户当前选中的版本
	rows, err := pool.Query(ctx, `SELECT s.id, v.name, v.description, s.source, s.owner_user_id, s.author_name, s.published, s.market_visible,
			COALESCE(s.github_repo,''), COALESCE(s.github_stars,0), s.created_at, s.updated_at, us.enabled, us.installed_at,
			s.current_version, us.version
		FROM user_skills us
		JOIN skills s ON s.id=us.skill_id
		JOIN skill_versions v ON v.skill_id=s.id AND v.version=us.version
		WHERE us.user_id=$1
		ORDER BY (s.source='builtin') DESC, us.installed_at DESC, v.name ASC`, userID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var it Item
		var owner, author *string
		if err := rows.Scan(&it.ID, &it.Name, &it.Description, &it.Source, &owner, &author, &it.Published, &it.MarketVisible, &it.GitHubRepo, &it.GitHubStars, &it.CreatedAt, &it.UpdatedAt, &it.Enabled, &it.InstalledAt, &it.Version, &it.InstalledVersion); err != nil {
			rows.Close()
			return out, err
		}
		it.Builtin = it.Source == "builtin"
		it.Owned = owner != nil && *owner == userID
		it.Installed = true
		it.ViewedVersion = it.InstalledVersion
		if author != nil {
			it.AuthorName = *author
		}
		out.Installed = append(out.Installed, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	// GitHub 热门
	rows, err = pool.Query(ctx, `SELECT s.id, s.name, s.description, s.source, s.author_name, s.github_repo, COALESCE(s.github_stars,0), s.created_at, s.updated_at,
			EXISTS(SELECT 1 FROM user_skills us WHERE us.user_id=$1 AND us.skill_id=s.id),
			s.current_version, COALESCE((SELECT us.version FROM user_skills us WHERE us.user_id=$1 AND us.skill_id=s.id),0)
		FROM skills s WHERE s.source='github' AND s.market_visible=TRUE
		ORDER BY s.sort_order ASC, s.github_stars DESC, s.id ASC`, userID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var it Item
		if err := rows.Scan(&it.ID, &it.Name, &it.Description, &it.Source, &it.AuthorName, &it.GitHubRepo, &it.GitHubStars, &it.CreatedAt, &it.UpdatedAt, &it.Installed, &it.Version, &it.InstalledVersion); err != nil {
			rows.Close()
			return out, err
		}
		it.ViewedVersion = it.Version
		out.MarketGitHub = append(out.MarketGitHub, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	// 用户贡献
	rows, err = pool.Query(ctx, `SELECT s.id, s.name, s.description, s.source, s.owner_user_id, s.author_name, s.published, s.created_at, s.updated_at,
			EXISTS(SELECT 1 FROM user_skills us WHERE us.user_id=$1 AND us.skill_id=s.id),
			s.current_version, COALESCE((SELECT us.version FROM user_skills us WHERE us.user_id=$1 AND us.skill_id=s.id),0)
		FROM skills s WHERE s.source='user' AND s.published=TRUE AND s.market_visible=TRUE
		ORDER BY s.published_at DESC NULLS LAST, s.created_at DESC, s.id ASC`, userID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var it Item
		var owner *string
		if err := rows.Scan(&it.ID, &it.Name, &it.Description, &it.Source, &owner, &it.AuthorName, &it.Published, &it.CreatedAt, &it.UpdatedAt, &it.Installed, &it.Version, &it.InstalledVersion); err != nil {
			rows.Close()
			return out, err
		}
		it.Owned = owner != nil && *owner == userID
		it.ViewedVersion = it.Version
		out.MarketContributed = append(out.MarketContributed, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	// 我的（作者总是看到最新版本）
	rows, err = pool.Query(ctx, `SELECT s.id, s.name, s.description, s.instructions, s.published, s.author_name, s.created_at, s.updated_at,
			EXISTS(SELECT 1 FROM user_skills us WHERE us.user_id=$1 AND us.skill_id=s.id),
			s.current_version, COALESCE((SELECT us.version FROM user_skills us WHERE us.user_id=$1 AND us.skill_id=s.id),0)
		FROM skills s WHERE s.owner_user_id=$1 AND s.source='user'
		ORDER BY s.created_at DESC, s.id DESC`, userID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var it Item
		if err := rows.Scan(&it.ID, &it.Name, &it.Description, &it.Instructions, &it.Published, &it.AuthorName, &it.CreatedAt, &it.UpdatedAt, &it.Installed, &it.Version, &it.InstalledVersion); err != nil {
			rows.Close()
			return out, err
		}
		it.Source = "user"
		it.Owned = true
		it.ViewedVersion = it.Version
		out.Mine = append(out.Mine, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	counts := usageCounts(ctx, pool)
	for _, list := range [][]Item{out.MarketGitHub, out.MarketContributed, out.Installed, out.Mine} {
		for i := range list {
			list[i].UsageCount = counts[list[i].ID]
		}
	}
	return out, nil
}

// usageCounts 统计每个技能在用户消息中被使用的次数（按消息去重）。
func usageCounts(ctx context.Context, pool *pgxpool.Pool) map[string]int64 {
	counts := map[string]int64{}
	if pool == nil {
		return counts
	}
	rows, err := pool.Query(ctx, `SELECT ref->>'id', COUNT(DISTINCT m.id)::bigint
		FROM messages m
		CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(m.skill_refs)='array' THEN m.skill_refs ELSE '[]'::jsonb END) ref
		WHERE COALESCE(ref->>'id','') <> ''
		GROUP BY 1`)
	if err != nil {
		return counts
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var count int64
		if err := rows.Scan(&id, &count); err == nil {
			counts[id] = count
		}
	}
	return counts
}

// GetDetailForUser 返回某个技能的详情与版本列表；version<=0 时优先显示用户已安装版本，否则显示最新版本。
func GetDetailForUser(ctx context.Context, pool *pgxpool.Pool, userID, id string, version int) (Item, error) {
	var it Item
	var owner, author *string
	var currentVersion, installedVersion int
	err := pool.QueryRow(ctx, `SELECT s.id, s.name, s.description, s.instructions, s.source, s.owner_user_id, s.author_name,
			s.published, s.market_visible, COALESCE(s.github_repo,''), COALESCE(s.github_stars,0), s.created_at, s.updated_at,
			s.current_version, COALESCE(us.enabled, FALSE), (us.user_id IS NOT NULL), COALESCE(us.installed_at,''), COALESCE(us.version,0)
		FROM skills s LEFT JOIN user_skills us ON us.skill_id=s.id AND us.user_id=$2
		WHERE s.id=$1 AND (
			s.source='builtin'
			OR (s.source='github' AND s.market_visible=TRUE)
			OR (s.source='user' AND s.owner_user_id=$2)
			OR (s.source='user' AND s.published=TRUE AND s.market_visible=TRUE)
			OR us.user_id IS NOT NULL
		)`, id, userID).Scan(&it.ID, &it.Name, &it.Description, &it.Instructions, &it.Source, &owner, &author,
		&it.Published, &it.MarketVisible, &it.GitHubRepo, &it.GitHubStars, &it.CreatedAt, &it.UpdatedAt,
		&currentVersion, &it.Enabled, &it.Installed, &it.InstalledAt, &installedVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return it, ErrNotFound
	}
	if err != nil {
		return it, err
	}
	it.Builtin = it.Source == "builtin"
	it.Owned = owner != nil && *owner == userID && it.Source == "user"
	if author != nil {
		it.AuthorName = *author
	}
	it.Version = currentVersion
	it.InstalledVersion = installedVersion
	target := version
	if target <= 0 {
		if installedVersion > 0 {
			target = installedVersion
		} else {
			target = currentVersion
		}
	}
	var vName, vDesc, vInstr, vCreated string
	var vPublished *string
	err = pool.QueryRow(ctx, `SELECT name, description, instructions, created_at, published_at FROM skill_versions WHERE skill_id=$1 AND version=$2`, id, target).
		Scan(&vName, &vDesc, &vInstr, &vCreated, &vPublished)
	if errors.Is(err, pgx.ErrNoRows) {
		if target != currentVersion {
			return it, ErrNotFound
		}
		vName, vDesc, vInstr, vCreated = it.Name, it.Description, it.Instructions, it.UpdatedAt
	} else if err != nil {
		return it, err
	}
	if it.Source == "user" && !it.Owned && vPublished == nil {
		return it, ErrNotFound
	}
	it.Name = vName
	it.Description = vDesc
	it.Instructions = vInstr
	it.UpdatedAt = vCreated
	it.ViewedVersion = target

	rows, err := pool.Query(ctx, `SELECT version, created_at, COALESCE(published_at,'') FROM skill_versions WHERE skill_id=$1 ORDER BY version DESC`, id)
	if err != nil {
		return it, err
	}
	defer rows.Close()
	it.Versions = []VersionInfo{}
	for rows.Next() {
		var vi VersionInfo
		if err := rows.Scan(&vi.Version, &vi.CreatedAt, &vi.PublishedAt); err != nil {
			return it, err
		}
		vi.Public = it.Source != "user" || vi.PublishedAt != ""
		if it.Source == "user" && !it.Owned && !vi.Public {
			continue
		}
		vi.Current = vi.Version == currentVersion
		it.Versions = append(it.Versions, vi)
	}
	if err := rows.Err(); err != nil {
		return it, err
	}
	_ = pool.QueryRow(ctx, `SELECT COUNT(DISTINCT m.id)::bigint
		FROM messages m
		CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(m.skill_refs)='array' THEN m.skill_refs ELSE '[]'::jsonb END) ref
		WHERE ref->>'id'=$1`, id).Scan(&it.UsageCount)
	return it, nil
}

// InstalledEnabledList 供输入框选择器使用：仅返回已安装且启用的技能名称与描述。
func InstalledEnabledList(ctx context.Context, pool *pgxpool.Pool, userID string) ([]CatalogItem, error) {
	return Catalog(ctx, pool, userID)
}

// MarshalRefs / UnmarshalRefs 读写 messages.skill_refs JSON。
func MarshalRefs(refs []Ref) []byte {
	if len(refs) == 0 {
		return []byte("[]")
	}
	raw, err := json.Marshal(refs)
	if err != nil {
		return []byte("[]")
	}
	return raw
}

func ParseRefs(raw []byte) []Ref {
	if len(raw) == 0 {
		return nil
	}
	var refs []Ref
	if err := json.Unmarshal(raw, &refs); err != nil {
		return nil
	}
	cleaned := make([]Ref, 0, len(refs))
	for _, ref := range refs {
		ref.ID = strings.TrimSpace(ref.ID)
		if ref.ID == "" {
			continue
		}
		cleaned = append(cleaned, ref)
	}
	return cleaned
}

func ParseRefsString(raw string) []Ref {
	return ParseRefs([]byte(raw))
}

// DetailForTool 返回供 agent 工具使用的简洁信息。
func DetailForTool(s Skill) string {
	payload := map[string]any{
		"id": s.ID, "name": s.Name, "version": s.Version, "description": s.Description, "instructions": s.Instructions,
		"source": s.Source, "published": s.Published, "authorName": s.AuthorName,
	}
	raw, _ := json.Marshal(payload)
	return string(raw)
}
