package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"chatlite/config"
	"chatlite/internal/application/skills"
	"chatlite/internal/application/themes"
	"chatlite/internal/platform/httpx"
)

func (a *App) registerAdmin(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/monitor", a.withAdmin(a.adminMonitor))
	mux.HandleFunc("POST /api/admin/themes/{id}/unpublish", a.withAdmin(a.adminUnpublishTheme))
	mux.HandleFunc("POST /api/admin/skills/{id}/unpublish", a.withAdmin(a.adminUnpublishSkill))
	mux.HandleFunc("POST /api/admin/shares/gc", a.withAdmin(a.adminRunShareGC))
}

func (a *App) adminRunShareGC(w http.ResponseWriter, r *http.Request) {
	deleted, err := RunShareGC(r.Context(), a.Pool)
	if err != nil {
		httpx.Error(w, 500, "分享快照回收失败")
		return
	}
	httpx.WriteJSON(w, 200, map[string]any{"ok": true, "deleted": deleted})
}

func (a *App) adminUnpublishTheme(w http.ResponseWriter, r *http.Request) {
	if err := themes.UnpublishThemeByAdmin(r.Context(), a.Pool, r.PathValue("id")); err != nil {
		writeThemeErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]bool{"ok": true})
}

func (a *App) adminUnpublishSkill(w http.ResponseWriter, r *http.Request) {
	if err := skills.UnpublishByAdmin(r.Context(), a.Pool, r.PathValue("id")); err != nil {
		writeSkillErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]bool{"ok": true})
}

type collectorCPU struct {
	UsagePercent float64 `json:"usagePercent"`
	Cores        int     `json:"cores"`
	Load1        float64 `json:"load1"`
}

type collectorMemory struct {
	Total        uint64  `json:"total"`
	Used         uint64  `json:"used"`
	Available    uint64  `json:"available"`
	UsagePercent float64 `json:"usagePercent"`
	SwapTotal    uint64  `json:"swapTotal"`
	SwapUsed     uint64  `json:"swapUsed"`
}

type collectorDisk struct {
	Total        uint64  `json:"total"`
	Used         uint64  `json:"used"`
	Available    uint64  `json:"available"`
	UsagePercent float64 `json:"usagePercent"`
}

type collectorNetwork struct {
	Interface     string  `json:"interface"`
	RxBytesPerSec float64 `json:"rxBytesPerSec"`
	TxBytesPerSec float64 `json:"txBytesPerSec"`
	RxTotal       uint64  `json:"rxTotal"`
	TxTotal       uint64  `json:"txTotal"`
}

type collectorSandbox struct {
	Running          int     `json:"running"`
	Stopped          int     `json:"stopped"`
	Abnormal         int     `json:"abnormal"`
	Total            int     `json:"total"`
	ConcurrencyLimit int     `json:"concurrencyLimit"`
	CPUPercent       float64 `json:"cpuPercent"`
	MemoryBytes      uint64  `json:"memoryBytes"`
}

type collectorSnapshot struct {
	Name        string           `json:"name"`
	Hostname    string           `json:"hostname"`
	CollectedAt string           `json:"collectedAt"`
	CPU         collectorCPU     `json:"cpu"`
	Memory      collectorMemory  `json:"memory"`
	Disk        collectorDisk    `json:"disk"`
	Network     collectorNetwork `json:"network"`
	Sandbox     collectorSandbox `json:"sandbox"`
}

type monitorServer struct {
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	URL       string             `json:"url"`
	Online    bool               `json:"online"`
	Error     string             `json:"error,omitempty"`
	Snapshot  *collectorSnapshot `json:"snapshot,omitempty"`
	UpdatedAt string             `json:"updatedAt,omitempty"`
}

type tokenRankingItem struct {
	UserID           string `json:"userId"`
	Email            string `json:"email"`
	TotalTokens      int64  `json:"totalTokens"`
	PromptTokens     int64  `json:"promptTokens"`
	CompletionTokens int64  `json:"completionTokens"`
	Requests         int64  `json:"requests"`
}

type imageRankingItem struct {
	UserID      string `json:"userId"`
	Email       string `json:"email"`
	TotalImages int64  `json:"totalImages"`
}

type monitorSummary struct {
	UserCount   int   `json:"userCount"`
	TotalTokens int64 `json:"totalTokens"`
	TotalImages int64 `json:"totalImages"`
}

type monitorPayload struct {
	Servers      []monitorServer    `json:"servers"`
	TokenRanking []tokenRankingItem `json:"tokenRanking"`
	ImageRanking []imageRankingItem `json:"imageRanking"`
	Summary      monitorSummary     `json:"summary"`
	Token        string             `json:"-"`
	CollectedAt  string             `json:"collectedAt"`
}

func fetchCollector(ctx context.Context, node config.MonitorNode, token string) monitorServer {
	out := monitorServer{ID: node.ID, Name: node.Name, URL: node.URL}
	if token == "" {
		out.Error = "监控令牌未配置"
		return out
	}
	if node.URL == "" {
		out.Error = "监控地址未配置"
		return out
	}
	reqCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, node.URL, nil)
	if err != nil {
		out.Error = "监控地址无效"
		return out
	}
	req.Header.Set("X-Monitor-Token", token)
	client := &http.Client{Timeout: 3 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		out.Error = "无法连接采集器"
		return out
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		out.Error = fmt.Sprintf("采集器返回 HTTP %d", res.StatusCode)
		return out
	}
	var snap collectorSnapshot
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&snap); err != nil {
		out.Error = "采集器返回数据无效"
		return out
	}
	out.Online = true
	out.Snapshot = &snap
	out.UpdatedAt = snap.CollectedAt
	return out
}

func (a *App) adminMonitor(w http.ResponseWriter, r *http.Request) {
	cfg := config.Current().Monitor
	servers := make([]monitorServer, len(cfg.Nodes))
	if len(servers) == 0 {
		servers = []monitorServer{}
	}
	var wg sync.WaitGroup
	for i, node := range cfg.Nodes {
		wg.Add(1)
		go func(idx int, n config.MonitorNode) {
			defer wg.Done()
			servers[idx] = fetchCollector(r.Context(), n, cfg.Token)
		}(i, node)
	}
	wg.Wait()

	payload := monitorPayload{
		Servers:      servers,
		TokenRanking: []tokenRankingItem{},
		ImageRanking: []imageRankingItem{},
		CollectedAt:  time.Now().UTC().Format(time.RFC3339),
	}

	tokenRows, err := a.Pool.Query(r.Context(), `SELECT u.id, u.email,
			COALESCE(SUM(t.total_tokens),0)::bigint,
			COALESCE(SUM(t.prompt_tokens),0)::bigint,
			COALESCE(SUM(t.completion_tokens),0)::bigint,
			COUNT(t.id)::bigint
		FROM users u LEFT JOIN token_usage t ON t.user_id=u.id
		GROUP BY u.id, u.email
		ORDER BY 3 DESC, u.email ASC`)
	if err != nil {
		httpx.Error(w, 500, "读取用户用量失败")
		return
	}
	for tokenRows.Next() {
		var item tokenRankingItem
		if err := tokenRows.Scan(&item.UserID, &item.Email, &item.TotalTokens, &item.PromptTokens, &item.CompletionTokens, &item.Requests); err == nil {
			payload.TokenRanking = append(payload.TokenRanking, item)
			payload.Summary.TotalTokens += item.TotalTokens
		}
	}
	tokenRows.Close()
	if err := tokenRows.Err(); err != nil {
		httpx.Error(w, 500, "读取用户用量失败")
		return
	}

	imageRows, err := a.Pool.Query(r.Context(), `SELECT u.id, u.email, COALESCE(SUM(x.cnt),0)::bigint
		FROM users u
		LEFT JOIN (SELECT user_id, COUNT(*)::bigint AS cnt FROM image_usage GROUP BY user_id) x ON x.user_id=u.id
		GROUP BY u.id, u.email
		ORDER BY 3 DESC, u.email ASC`)
	if err != nil {
		httpx.Error(w, 500, "读取图片用量失败")
		return
	}
	for imageRows.Next() {
		var item imageRankingItem
		if err := imageRows.Scan(&item.UserID, &item.Email, &item.TotalImages); err == nil {
			payload.ImageRanking = append(payload.ImageRanking, item)
			payload.Summary.TotalImages += item.TotalImages
		}
	}
	imageRows.Close()
	if err := imageRows.Err(); err != nil {
		httpx.Error(w, 500, "读取图片用量失败")
		return
	}
	payload.Summary.UserCount = len(payload.TokenRanking)

	httpx.WriteJSON(w, 200, payload)
}
