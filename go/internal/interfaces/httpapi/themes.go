package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"chatlite/internal/application/themes"
	"chatlite/internal/platform/httpx"
)

func (a *App) registerThemes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/themes", a.withAuth(a.listThemes))
	mux.HandleFunc("GET /api/themes/active", a.withAuth(a.activeTheme))
	mux.HandleFunc("GET /api/themes/{id}", a.withAuth(a.themeDetail))
	mux.HandleFunc("POST /api/themes", a.withAuth(a.createTheme))
	mux.HandleFunc("POST /api/themes/import", a.withAuth(a.importTheme))
	mux.HandleFunc("PUT /api/themes/{id}", a.withAuth(a.updateTheme))
	mux.HandleFunc("DELETE /api/themes/{id}", a.withAuth(a.deleteTheme))
	mux.HandleFunc("POST /api/themes/{id}/apply", a.withAuth(a.applyTheme))
	mux.HandleFunc("DELETE /api/themes/{id}/apply", a.withAuth(a.removeAppliedTheme))
	mux.HandleFunc("POST /api/themes/{id}/publish", a.withAuth(a.publishTheme))
	mux.HandleFunc("POST /api/themes/{id}/unpublish", a.withAuth(a.unpublishTheme))
}

func themeErrorStatus(err error) int {
	switch {
	case errors.Is(err, themes.ErrNotFound):
		return 404
	case errors.Is(err, themes.ErrForbidden):
		return 403
	case errors.Is(err, themes.ErrBuiltin):
		return 400
	case errors.Is(err, themes.ErrNotApplied):
		return 400
	default:
		return 400
	}
}

func writeThemeErr(w http.ResponseWriter, err error) {
	if err == nil {
		return
	}
	httpx.Error(w, themeErrorStatus(err), err.Error())
}

func parseThemeTokens(value any) (map[string]string, error) {
	if value == nil {
		return nil, errors.New("缺少 tokens")
	}
	raw, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("tokens 必须是对象")
	}
	out := make(map[string]string, len(raw))
	for key, item := range raw {
		text, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("token %s 的值必须是字符串", key)
		}
		out[key] = text
	}
	return out, nil
}

func checkThemeVersion(body map[string]any) error {
	version, exists := body["version"]
	if !exists || version == nil {
		return nil
	}
	if n, ok := version.(float64); ok && n == 1 {
		return nil
	}
	if n, ok := version.(json.Number); ok && strings.TrimSpace(n.String()) == "1" {
		return nil
	}
	if s, ok := version.(string); ok && strings.TrimSpace(s) == "1" {
		return nil
	}
	return errors.New("仅支持 version 1 的主题 JSON")
}

func (a *App) listThemes(w http.ResponseWriter, r *http.Request) {
	payload, err := themes.ListForUser(r.Context(), a.Pool, authFrom(r).UserID)
	if err != nil {
		httpx.Error(w, 500, "主题读取失败")
		return
	}
	httpx.WriteJSON(w, 200, payload)
}

func (a *App) activeTheme(w http.ResponseWriter, r *http.Request) {
	payload, err := themes.ListForUser(r.Context(), a.Pool, authFrom(r).UserID)
	if err != nil {
		httpx.Error(w, 500, "主题读取失败")
		return
	}
	httpx.WriteJSON(w, 200, map[string]any{"theme": payload.ActiveTheme})
}

func (a *App) createTheme(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	body := httpx.ReadJSON(r, 1<<20)
	if err := checkThemeVersion(body); err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	tokens, err := parseThemeTokens(body["tokens"])
	if err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	theme, err := themes.CreateTheme(r.Context(), a.Pool, user.UserID, httpx.AsString(body["name"]), httpx.AsString(body["scheme"]), tokens)
	if err != nil {
		writeThemeErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]any{"ok": true, "id": theme.ID, "theme": theme})
}

func (a *App) importTheme(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	body := httpx.ReadJSON(r, 1<<20)
	if err := checkThemeVersion(body); err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	theme := body["theme"]
	if themeMap, ok := theme.(map[string]any); ok {
		body = themeMap
		if err := checkThemeVersion(body); err != nil {
			httpx.Error(w, 400, err.Error())
			return
		}
	}
	tokens, err := parseThemeTokens(body["tokens"])
	if err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	created, err := themes.CreateTheme(r.Context(), a.Pool, user.UserID, httpx.AsString(body["name"]), httpx.AsString(body["scheme"]), tokens)
	if err != nil {
		writeThemeErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]any{"ok": true, "id": created.ID, "theme": created})
}

func (a *App) updateTheme(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	body := httpx.ReadJSON(r, 1<<20)
	input := themes.UpdateInput{}
	if raw, exists := body["name"]; exists {
		value := httpx.AsString(raw)
		input.Name = &value
	}
	if raw, exists := body["scheme"]; exists {
		value := httpx.AsString(raw)
		input.Scheme = &value
	}
	if raw, exists := body["tokens"]; exists && raw != nil {
		tokens, err := parseThemeTokens(raw)
		if err != nil {
			httpx.Error(w, 400, err.Error())
			return
		}
		input.Tokens = tokens
	}
	theme, err := themes.UpdateTheme(r.Context(), a.Pool, user.UserID, r.PathValue("id"), input)
	if err != nil {
		writeThemeErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]any{"ok": true, "theme": theme})
}

func (a *App) deleteTheme(w http.ResponseWriter, r *http.Request) {
	if err := themes.DeleteMine(r.Context(), a.Pool, authFrom(r).UserID, r.PathValue("id")); err != nil {
		writeThemeErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]bool{"ok": true})
}

func (a *App) themeDetail(w http.ResponseWriter, r *http.Request) {
	version := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("version")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			version = parsed
		}
	}
	item, versions, err := themes.GetThemeDetail(r.Context(), a.Pool, authFrom(r).UserID, r.PathValue("id"), version)
	if err != nil {
		writeThemeErr(w, err)
		return
	}
	item.Versions = versions
	httpx.WriteJSON(w, 200, map[string]any{"theme": item, "versions": versions})
}

func (a *App) applyTheme(w http.ResponseWriter, r *http.Request) {
	version := 0
	if r.Body != nil {
		body := httpx.ReadJSON(r, 1<<20)
		if raw, ok := body["version"]; ok {
			switch n := raw.(type) {
			case json.Number:
				if parsed, err := n.Int64(); err == nil && parsed > 0 {
					version = int(parsed)
				}
			case float64:
				if n > 0 {
					version = int(n)
				}
			}
		}
	}
	if err := themes.ApplyTheme(r.Context(), a.Pool, authFrom(r).UserID, r.PathValue("id"), version); err != nil {
		writeThemeErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]any{"ok": true, "version": version})
}

func (a *App) removeAppliedTheme(w http.ResponseWriter, r *http.Request) {
	if err := themes.RemoveAppliedTheme(r.Context(), a.Pool, authFrom(r).UserID, r.PathValue("id")); err != nil {
		writeThemeErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]bool{"ok": true})
}

func (a *App) publishTheme(w http.ResponseWriter, r *http.Request) {
	body := httpx.ReadJSON(r, 1<<20)
	if err := themes.PublishTheme(r.Context(), a.Pool, authFrom(r).UserID, r.PathValue("id"), httpx.AsString(body["authorName"])); err != nil {
		writeThemeErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]bool{"ok": true})
}

func (a *App) unpublishTheme(w http.ResponseWriter, r *http.Request) {
	if err := themes.UnpublishTheme(r.Context(), a.Pool, authFrom(r).UserID, r.PathValue("id")); err != nil {
		writeThemeErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]bool{"ok": true})
}
