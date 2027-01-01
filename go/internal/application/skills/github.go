package skills

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"
	"gopkg.in/yaml.v3"

	"chatlite/internal/platform/idgen"
)

const (
	defaultSyncQuery = "agent skills in:name,description"
	githubAPIBase    = "https://api.github.com"
	maxSyncSkills    = 30
	maxPerRepo       = 5
	maxReposToScan   = 25
	syncInterval     = 24 * time.Hour
	syncLockKey      = "chat_lite_github_skill_sync"
)

type githubClient struct {
	token string
	http  *http.Client
}

func newGitHubClient(token string) *githubClient {
	return &githubClient{token: strings.TrimSpace(token), http: &http.Client{Timeout: 20 * time.Second}}
}

func (c *githubClient) get(ctx context.Context, rawURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "chat-lite-skill-sync")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("GitHub API %d: %s", res.StatusCode, clipText(string(body), 160))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(body, out)
}

type searchReposResponse struct {
	Items []struct {
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
		Stargazers    int    `json:"stargazers_count"`
		Description   string `json:"description"`
	} `json:"items"`
}

type repoTreeResponse struct {
	Tree []struct {
		Path string `json:"path"`
		Type string `json:"type"`
	} `json:"tree"`
	Truncated bool `json:"truncated"`
}

type repoContentResponse struct {
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
}

type frontMatter struct {
	Name        string `yaml:"name"`
	Description string `json:"description" yaml:"description"`
}

var nonSlugRE = regexp.MustCompile(`[^a-z0-9]+`)

func slugifySkillName(value, fallback string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = nonSlugRE.ReplaceAllString(value, "-")
	value = strings.Trim(value, "-")
	for len(value) > 0 && (value[0] < 'a' || value[0] > 'z') && (value[0] < '0' || value[0] > '9') {
		value = strings.TrimPrefix(value[1:], "-")
	}
	if len(value) > MaxNameLen {
		value = strings.TrimRight(value[:MaxNameLen], "-")
	}
	if value == "" {
		return fallback
	}
	return value
}

func githubSkillID(repo, filePath string) string {
	return "gh_" + idgen.SHA256(repo + "\n" + filePath)[:20]
}

func clipText(value string, max int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= max {
		return string(runes)
	}
	return string(runes[:max]) + "…"
}

func truncateRunes(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max])
}

// parseSkillMarkdown 解析 SKILL.md 的 YAML front matter 与正文。
func parseSkillMarkdown(raw string) (name, description, instructions string) {
	text := strings.TrimPrefix(raw, "\ufeff")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	body := text
	if strings.HasPrefix(text, "---\n") {
		rest := text[4:]
		if end := strings.Index(rest, "\n---"); end >= 0 {
			meta := rest[:end]
			body = strings.TrimPrefix(rest[end+4:], "\n")
			var fm frontMatter
			if err := yaml.Unmarshal([]byte(meta), &fm); err == nil {
				name = strings.TrimSpace(fm.Name)
				description = strings.TrimSpace(fm.Description)
			} else {
				// 简单回退：逐行读取 name/description
				for _, line := range strings.Split(meta, "\n") {
					key, value, ok := strings.Cut(line, ":")
					if !ok {
						continue
					}
					value = strings.Trim(strings.TrimSpace(value), `"'`)
					switch strings.ToLower(strings.TrimSpace(key)) {
					case "name":
						name = value
					case "description":
						description = value
					}
				}
			}
		}
	}
	instructions = strings.TrimSpace(body)
	return name, description, instructions
}

type syncedSkill struct {
	ID           string
	Name         string
	Description  string
	Instructions string
	Repo         string
	Stars        int
	SortOrder    int
}

// SyncGitHub 按关键词 + Star 搜索仓库，每个仓库最多取 5 个 SKILL.md，凑满前 30 个技能。
func SyncGitHub(ctx context.Context, pool *pgxpool.Pool, token, query string) error {
	if pool == nil {
		return nil
	}
	query = strings.TrimSpace(query)
	if query == "" {
		query = defaultSyncQuery
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext($1))`, syncLockKey).Scan(&locked); err != nil {
		return err
	}
	if !locked {
		log.Printf("[skills-sync] skipped: another node is syncing")
		return nil
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock(hashtext($1))`, syncLockKey)
	}()

	client := newGitHubClient(token)
	if client.token == "" {
		log.Printf("[skills-sync] GITHUB_TOKEN 未配置，跳过同步")
		return errors.New("GITHUB_TOKEN 未配置")
	}
	var list []syncedSkill
	for page := 1; page <= 2 && len(list) < maxSyncSkills; page++ {
		searchURL := fmt.Sprintf("%s/search/repositories?q=%s&sort=stars&order=desc&per_page=50&page=%d", githubAPIBase, url.QueryEscape(query), page)
		var res searchReposResponse
		if err := client.get(ctx, searchURL, &res); err != nil {
			return fmt.Errorf("搜索仓库失败: %w", err)
		}
		if len(res.Items) == 0 {
			break
		}
		for i, repo := range res.Items {
			if len(list) >= maxSyncSkills {
				break
			}
			if page == 1 && i >= maxReposToScan {
				break
			}
			branch := repo.DefaultBranch
			if branch == "" {
				branch = "main"
			}
			treeURL := fmt.Sprintf("%s/repos/%s/git/trees/%s?recursive=1", githubAPIBase, repo.FullName, url.PathEscape(branch))
			var tree repoTreeResponse
			if err := client.get(ctx, treeURL, &tree); err != nil {
				log.Printf("[skills-sync] tree failed repo=%s err=%v", repo.FullName, err)
				continue
			}
			var paths []string
			for _, entry := range tree.Tree {
				if entry.Type != "blob" {
					continue
				}
				if strings.EqualFold(path.Base(entry.Path), "SKILL.md") {
					paths = append(paths, entry.Path)
				}
			}
			if len(paths) == 0 {
				continue
			}
			sort.Slice(paths, func(a, b int) bool {
				// 优先较浅路径，保证顶层技能先入选
				da, db := strings.Count(paths[a], "/"), strings.Count(paths[b], "/")
				if da != db {
					return da < db
				}
				return paths[a] < paths[b]
			})
			if len(paths) > maxPerRepo {
				paths = paths[:maxPerRepo]
			}
			fetchedThisRepo := 0
			for _, filePath := range paths {
				if len(list) >= maxSyncSkills {
					break
				}
				contentURL := fmt.Sprintf("%s/repos/%s/contents/%s?ref=%s", githubAPIBase, repo.FullName, escapePathSegments(filePath), url.QueryEscape(branch))
				var content repoContentResponse
				if err := client.get(ctx, contentURL, &content); err != nil {
					log.Printf("[skills-sync] content failed repo=%s path=%s err=%v", repo.FullName, filePath, err)
					continue
				}
				var raw []byte
				if strings.EqualFold(content.Encoding, "base64") {
					clean := strings.ReplaceAll(content.Content, "\n", "")
					decoded, decErr := base64.StdEncoding.DecodeString(clean)
					if decErr != nil {
						continue
					}
					raw = decoded
				} else {
					raw = []byte(content.Content)
				}
				name, desc, instructions := parseSkillMarkdown(string(raw))
				if strings.TrimSpace(instructions) == "" {
					continue
				}
				fallback := slugifySkillName(path.Base(path.Dir(filePath)), "skill")
				name = slugifySkillName(name, fallback)
				if strings.TrimSpace(desc) == "" {
					desc = repo.Description
				}
				desc = truncateRunes(strings.TrimSpace(desc), MaxDescriptionLen)
				instructions = truncateRunes(instructions, MaxInstructionsLen)
				if _, _, _, err := ValidateFields(name, desc, instructions); err != nil {
					continue
				}
				list = append(list, syncedSkill{
					ID:           githubSkillID(repo.FullName, filePath),
					Name:         name,
					Description:  desc,
					Instructions: instructions,
					Repo:         repo.FullName,
					Stars:        repo.Stargazers,
					SortOrder:    len(list),
				})
				fetchedThisRepo++
			}
			if fetchedThisRepo > 0 {
				log.Printf("[skills-sync] repo=%s stars=%d skills=%d total=%d", repo.FullName, repo.Stargazers, fetchedThisRepo, len(list))
			}
		}
	}
	if len(list) == 0 {
		return errors.New("未解析到任何技能")
	}
	now := idgen.NowISO()
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	ids := make([]string, 0, len(list))
	for _, item := range list {
		ids = append(ids, item.ID)
		if _, err := tx.Exec(ctx, `
			INSERT INTO skills (id,name,description,instructions,source,owner_user_id,author_name,published,market_visible,github_repo,github_stars,sort_order,current_version,created_at,updated_at)
			VALUES ($1,$2,$3,$4,'github',NULL,'',FALSE,TRUE,$5,$6,$7,1,$8,$8)
			ON CONFLICT (id) DO UPDATE SET
				name=EXCLUDED.name, description=EXCLUDED.description, instructions=EXCLUDED.instructions,
				github_repo=EXCLUDED.github_repo, github_stars=EXCLUDED.github_stars, sort_order=EXCLUDED.sort_order,
				market_visible=TRUE, current_version=1, updated_at=EXCLUDED.updated_at`,
			item.ID, item.Name, item.Description, item.Instructions, item.Repo, item.Stars, item.SortOrder, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO skill_versions (skill_id,version,name,description,instructions,published_at,created_at)
			VALUES ($1,1,$2,$3,$4,NULL,$5)
			ON CONFLICT (skill_id,version) DO UPDATE SET
				name=EXCLUDED.name, description=EXCLUDED.description, instructions=EXCLUDED.instructions`,
			item.ID, item.Name, item.Description, item.Instructions, now); err != nil {
			return err
		}
	}
	// 不在最新榜单里的 GitHub 技能：先下架；无人持有的直接销毁，有用户持有的保留继续可用。
	if _, err := tx.Exec(ctx, `UPDATE skills SET market_visible=FALSE, updated_at=$1
		WHERE source='github' AND market_visible=TRUE AND NOT (id = ANY($2))`, now, ids); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM skills s
		WHERE s.source='github' AND s.market_visible=FALSE AND s.owner_user_id IS NULL
		  AND NOT EXISTS (SELECT 1 FROM user_skills us WHERE us.skill_id=s.id)
		  AND NOT (s.id = ANY($1))`, ids); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	log.Printf("[skills-sync] done skills=%d", len(list))
	return nil
}

func escapePathSegments(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

// lastGitHubSync 返回最近一次成功同步时间（根据 GitHub 技能 updated_at 推断）。
func lastGitHubSync(ctx context.Context, pool *pgxpool.Pool) time.Time {
	var raw *string
	if err := pool.QueryRow(ctx, `SELECT MAX(updated_at) FROM skills WHERE source='github'`).Scan(&raw); err != nil || raw == nil {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.000Z"} {
		if t, err := time.Parse(layout, *raw); err == nil {
			return t
		}
	}
	return time.Time{}
}

// StartGitHubSync 后台每天同步一次 GitHub 热门技能，失败保留旧数据。
func StartGitHubSync(ctx context.Context, pool *pgxpool.Pool, token, query string) {
	if pool == nil || strings.TrimSpace(token) == "" {
		log.Printf("[skills-sync] GITHUB_TOKEN 未配置，后台同步未启用")
		return
	}
	go func() {
		// 启动时异步执行，不阻塞服务启动。
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
		for {
			last := lastGitHubSync(ctx, pool)
			wait := time.Until(last.Add(syncInterval))
			if last.IsZero() || wait <= time.Second {
				syncCtx, cancel := context.WithTimeout(ctx, 8*time.Minute)
				err := SyncGitHub(syncCtx, pool, token, query)
				cancel()
				if err != nil {
					log.Printf("[skills-sync] failed: %v", err)
				}
				// 失败后 30 分钟再试，避免持续打爆 GitHub；成功则等满一天。
				if err != nil {
					wait = 30 * time.Minute
				} else {
					wait = syncInterval
				}
			}
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()
}

var _ = utf8.RuneCountInString
