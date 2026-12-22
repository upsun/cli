package mockapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"

	"github.com/go-chi/chi/v5"
)

// ProjectAddon is an add-on of a project in the Projects API. Its value is a quantity or a SKU, depending on the type.
type ProjectAddon struct {
	ID          string           `json:"id"`
	ProjectID   string           `json:"project_id"`
	Type        string           `json:"type"`
	Status      string           `json:"status"`
	Quantity    int              `json:"quantity,omitempty"`
	SKU         string           `json:"sku,omitempty"`
	PlanOptions map[string][]int `json:"plan_options,omitempty"`
	Links       HalLinks         `json:"_links,omitempty"`
}

const addonStatusActive = "active"

// SetProjectAddons sets the add-ons of a project.
func (s *store) SetProjectAddons(projectID string, addons []*ProjectAddon) {
	s.Lock()
	defer s.Unlock()
	if s.projectAddons == nil {
		s.projectAddons = make(map[string][]*ProjectAddon)
	}
	s.projectAddons[projectID] = slices.Clone(addons)
}

// ProjectAddon returns a copy of a project's add-on of a type, or nil if there is none.
func (s *store) ProjectAddon(projectID, addonType string) *ProjectAddon {
	s.RLock()
	defer s.RUnlock()
	if a := s.findProjectAddon(projectID, func(a *ProjectAddon) bool { return a.Type == addonType }); a != nil {
		c := *a
		return &c
	}
	return nil
}

func (s *store) findProjectAddon(projectID string, match func(*ProjectAddon) bool) *ProjectAddon {
	if i := slices.IndexFunc(s.projectAddons[projectID], match); i >= 0 {
		return s.projectAddons[projectID][i]
	}
	return nil
}

func (h *Handler) handleListProjectAddons(w http.ResponseWriter, req *http.Request) {
	h.RLock()
	defer h.RUnlock()
	p := h.findOrgProject(w, req)
	if p == nil {
		return
	}
	items := make([]*ProjectAddon, 0, len(h.projectAddons[p.ID]))
	for _, a := range h.projectAddons[p.ID] {
		items = append(items, projectAddonPayload(p, a))
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"count": len(items), "items": items})
}

// handleCreateProjectAddon creates an add-on. Like the API, it replaces a failed add-on of the same type.
func (h *Handler) handleCreateProjectAddon(w http.ResponseWriter, req *http.Request) {
	h.Lock()
	defer h.Unlock()
	p := h.findOrgProject(w, req)
	if p == nil {
		return
	}
	var body ProjectAddon
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Type == "" {
		writeProblem(w, http.StatusBadRequest, errors.New("invalid add-on"))
		return
	}
	a := h.findProjectAddon(p.ID, func(a *ProjectAddon) bool { return a.Type == body.Type })
	switch {
	case a == nil:
		a = &ProjectAddon{ID: "addon-" + body.Type, Type: body.Type}
		if h.projectAddons == nil {
			h.projectAddons = make(map[string][]*ProjectAddon)
		}
		h.projectAddons[p.ID] = append(h.projectAddons[p.ID], a)
	case a.Status != "failed":
		writeProblem(w, http.StatusConflict, errors.New("addon of type "+body.Type+" already exists"))
		return
	}
	a.Status, a.Quantity, a.SKU = "requested", body.Quantity, body.SKU
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(projectAddonPayload(p, a))
}

func (h *Handler) handlePatchProjectAddon(w http.ResponseWriter, req *http.Request) {
	h.Lock()
	defer h.Unlock()
	p := h.findOrgProject(w, req)
	if p == nil {
		return
	}
	id := chi.URLParam(req, "addon_id")
	a := h.findProjectAddon(p.ID, func(a *ProjectAddon) bool { return a.ID == id })
	if a == nil {
		writeProblem(w, http.StatusNotFound, errors.New("add-on not found"))
		return
	}
	if a.Status != addonStatusActive {
		writeProblem(w, http.StatusForbidden, errors.New("addon is not active"))
		return
	}
	var body struct {
		Quantity int    `json:"quantity"`
		SKU      string `json:"sku"`
	}
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		writeProblem(w, http.StatusBadRequest, errors.New("invalid add-on"))
		return
	}
	a.Quantity, a.SKU = body.Quantity, body.SKU
	_ = json.NewEncoder(w).Encode(projectAddonPayload(p, a))
}

func projectAddonPayload(p *Project, a *ProjectAddon) *ProjectAddon {
	c := *a
	c.ProjectID = p.ID
	c.Links = MakeHALLinks("self=/organizations/" + url.PathEscape(p.Organization) +
		"/projects/" + url.PathEscape(p.ID) + "/addons/" + url.PathEscape(a.ID))
	return &c
}
