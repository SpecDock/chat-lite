package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"chatlite/internal/application/skills"
	"chatlite/internal/platform/httpx"
)

func (a *App) registerSkills(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/skills", a.withAuth(a.listSkills))
	mux.HandleFunc("GET /api/skills/{id}", a.withAuth(a.skillDetail))
	mux.HandleFunc("POST /api/skills", a.withAuth(a.createSkill))
	mux.HandleFunc("PUT /api/skills/{id}", a.withAuth(a.updateSkill))
	mux.HandleFunc("DELETE /api/skills/{id}", a.withAuth(a.deleteSkill))
	mux.HandleFunc("POST /api/skills/{id}/install", a.withAuth(a.installSkill))
	mux.HandleFunc("DELETE /api/skills/{id}/install", a.withAuth(a.uninstallSkill))
	mux.HandleFunc("PATCH /api/skills/{id}/install", a.withAuth(a.toggleSkill))
	mux.HandleFunc("POST /api/skills/{id}/publish", a.withAuth(a.publishSkill))
	mux.HandleFunc("POST /api/skills/{id}/unpublish", a.withAuth(a.unpublishSkill))
}

func skillErrorStatus(err error) int {
	switch {
	case errors.Is(err, skills.ErrNotFound):
		return 404
	case errors.Is(err, skills.ErrForbidden):
		return 403
	case errors.Is(err, skills.ErrNameTaken):
		return 409
	case errors.Is(err, skills.ErrBuiltin), errors.Is(err, skills.ErrBuiltinDisabled), errors.Is(err, skills.ErrNotInstall):
		return 400
	default:
		return 400
	}
}

func writeSkillErr(w http.ResponseWriter, err error) {
	if err == nil {
		return
	}
	httpx.Error(w, skillErrorStatus(err), err.Error())
}

func (a *App) listSkills(w http.ResponseWriter, r *http.Request) {
	payload, err := skills.ListForUser(r.Context(), a.Pool, authFrom(r).UserID)
	if err != nil {
		httpx.Error(w, 500, "技能读取失败")
		return
	}
	httpx.WriteJSON(w, 200, payload)
}

func (a *App) skillDetail(w http.ResponseWriter, r *http.Request) {
	version := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("version")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			version = parsed
		}
	}
	skill, err := skills.GetDetailForUser(r.Context(), a.Pool, authFrom(r).UserID, r.PathValue("id"), version)
	if err != nil {
		writeSkillErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]any{"skill": skill})
}

func (a *App) createSkill(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	body := httpx.ReadJSON(r, 1<<20)
	skill, err := skills.CreateUserSkill(r.Context(), a.Pool, user.UserID,
		httpx.AsString(body["name"]), httpx.AsString(body["description"]), httpx.AsString(body["instructions"]))
	if err != nil {
		writeSkillErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]any{"ok": true, "id": skill.ID, "skill": skill})
}

func (a *App) updateSkill(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	body := httpx.ReadJSON(r, 1<<20)
	skill, err := skills.UpdateUserSkill(r.Context(), a.Pool, user.UserID, r.PathValue("id"),
		httpx.AsString(body["name"]), httpx.AsString(body["description"]), httpx.AsString(body["instructions"]))
	if err != nil {
		writeSkillErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]any{"ok": true, "skill": skill})
}

func (a *App) deleteSkill(w http.ResponseWriter, r *http.Request) {
	if err := skills.DeleteMine(r.Context(), a.Pool, authFrom(r).UserID, r.PathValue("id")); err != nil {
		writeSkillErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]bool{"ok": true})
}

func (a *App) installSkill(w http.ResponseWriter, r *http.Request) {
	version := 0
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
	if err := skills.Install(r.Context(), a.Pool, authFrom(r).UserID, r.PathValue("id"), version); err != nil {
		writeSkillErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]any{"ok": true, "version": version})
}

func (a *App) uninstallSkill(w http.ResponseWriter, r *http.Request) {
	if err := skills.Uninstall(r.Context(), a.Pool, authFrom(r).UserID, r.PathValue("id")); err != nil {
		writeSkillErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]bool{"ok": true})
}

func (a *App) toggleSkill(w http.ResponseWriter, r *http.Request) {
	body := httpx.ReadJSON(r, 1<<20)
	enabled, ok := body["enabled"].(bool)
	if !ok {
		httpx.Error(w, 400, "缺少 enabled 参数")
		return
	}
	if err := skills.SetEnabled(r.Context(), a.Pool, authFrom(r).UserID, r.PathValue("id"), enabled); err != nil {
		writeSkillErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]bool{"ok": true})
}

func (a *App) publishSkill(w http.ResponseWriter, r *http.Request) {
	body := httpx.ReadJSON(r, 1<<20)
	if err := skills.Publish(r.Context(), a.Pool, authFrom(r).UserID, r.PathValue("id"), strings.TrimSpace(httpx.AsString(body["authorName"]))); err != nil {
		writeSkillErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]bool{"ok": true})
}

func (a *App) unpublishSkill(w http.ResponseWriter, r *http.Request) {
	if err := skills.Unpublish(r.Context(), a.Pool, authFrom(r).UserID, r.PathValue("id")); err != nil {
		writeSkillErr(w, err)
		return
	}
	httpx.WriteJSON(w, 200, map[string]bool{"ok": true})
}
