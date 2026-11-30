// playersAPI is a minimal teaching implementation of a "game-side HTTP service":
// in-memory players CRUD plus a kick action, exporting its own contract at /openapi.json.
//
// The Agent-side openapi provider points at this service via providers.yaml:
//
//	providers:
//	  players:
//	    enabled: true
//	    type: openapi
//	    game_id: default
//	    env: dev
//	    config:
//	      baseUrl: "http://127.0.0.1:8091"
//	      openapiSpec: "http://127.0.0.1:8091/openapi.json"
//
// The Agent then registers every operation in the document as a function
// players.<operationId> (e.g. players.player.list), visible/callable in the Server catalog.
package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

type player struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Level int    `json:"level"`
}

// playersAPI holds in-memory data. A real service swaps in its own storage and logic;
// only two things must stay unchanged:
//  1. REST shape (method + path structure) — the platform derives capability from it;
//  2. /openapi.json matches the implementation — the Agent's contracts come from it.
type playersAPI struct {
	mu     sync.Mutex
	byID   map[string]*player
	order  []string
	nextID int
}

func newPlayersAPI() *playersAPI {
	api := &playersAPI{
		byID: map[string]*player{
			"1001": {ID: "1001", Name: "Ada", Level: 10},
			"1002": {ID: "1002", Name: "Ben", Level: 20},
			"1003": {ID: "1003", Name: "Cleo", Level: 33},
		},
		order:  []string{"1001", "1002", "1003"},
		nextID: 1004,
	}
	return api
}

func (a *playersAPI) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /openapi.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(a.openAPIDoc())
	})
	mux.HandleFunc("GET /players", a.list)
	mux.HandleFunc("POST /players", a.create)
	mux.HandleFunc("GET /players/{id}", a.get)
	mux.HandleFunc("PUT /players/{id}", a.update)
	mux.HandleFunc("DELETE /players/{id}", a.remove)
	mux.HandleFunc("POST /players/{id}/kick", a.kick)
}

// list handles GET /players. A {items, total} response with page/page_size query
// parameters lets the platform recognize pagination and generate the list page's bindings.
func (a *playersAPI) list(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page <= 0 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	if pageSize <= 0 {
		pageSize = 20
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	start := (page - 1) * pageSize
	if start > len(a.order) {
		start = len(a.order)
	}
	end := start + pageSize
	if end > len(a.order) {
		end = len(a.order)
	}
	items := make([]*player, 0, end-start)
	for _, id := range a.order[start:end] {
		items = append(items, a.byID[id])
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(a.order)})
}

func (a *playersAPI) get(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	p, ok := a.byID[r.PathValue("id")]
	a.mu.Unlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found", "message": "player not found"})
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (a *playersAPI) create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name  string `json:"name"`
		Level int    `json:"level"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "message": "name is required"})
		return
	}
	a.mu.Lock()
	id := strconv.Itoa(a.nextID)
	a.nextID++
	p := &player{ID: id, Name: req.Name, Level: req.Level}
	a.byID[id] = p
	a.order = append(a.order, id)
	a.mu.Unlock()
	writeJSON(w, http.StatusCreated, p)
}

func (a *playersAPI) update(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name  *string `json:"name"`
		Level *int    `json:"level"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "message": err.Error()})
		return
	}
	a.mu.Lock()
	p, ok := a.byID[r.PathValue("id")]
	if ok {
		if req.Name != nil {
			p.Name = *req.Name
		}
		if req.Level != nil {
			p.Level = *req.Level
		}
	}
	a.mu.Unlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found", "message": "player not found"})
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (a *playersAPI) remove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a.mu.Lock()
	_, ok := a.byID[id]
	if ok {
		delete(a.byID, id)
		for i, existing := range a.order {
			if existing == id {
				a.order = append(a.order[:i], a.order[i+1:]...)
				break
			}
		}
	}
	a.mu.Unlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found", "message": "player not found"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// kick handles POST /players/{id}/kick. Shapes outside the REST lifecycle are
// classified as actions (low confidence) in the catalog, suitable for row buttons.
func (a *playersAPI) kick(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	_, ok := a.byID[r.PathValue("id")]
	a.mu.Unlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found", "message": "player not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// openAPIDoc exports an OpenAPI 3.0 document consistent with the implementation.
//
// Writing notes (contracts and capability semantics are derived from these):
//   - operationId is the function name (players.<operationId>), stable — rename = replace;
//   - REST lifecycle shapes auto-derive capability:
//     GET /players -> collection_query, POST /players -> create,
//     GET /players/{id} -> item_query, PUT /players/{id} -> update,
//     DELETE /players/{id} -> delete, POST /players/{id}/kick -> action;
//   - list endpoints with page/page_size returning {items, total} get pagination;
//   - x-execution declares mode (sync = sync call, task = async job);
//   - x-risk / x-permission declare governance fields for catalog and permissions;
//   - describe only the API contract: no UI info (page schema, menus, locales).
func (a *playersAPI) openAPIDoc() map[string]any {
	playerSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id":    map[string]any{"type": "string"},
			"name":  map[string]any{"type": "string"},
			"level": map[string]any{"type": "integer"},
		},
		"required": []string{"id", "name"},
	}
	playerInput := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name":  map[string]any{"type": "string"},
			"level": map[string]any{"type": "integer"},
		},
		"required": []string{"name"},
	}
	jsonContent := func(schema map[string]any) map[string]any {
		return map[string]any{"application/json": map[string]any{"schema": schema}}
	}
	idParam := func() map[string]any {
		return map[string]any{
			"name": "id", "in": "path", "required": true,
			"schema": map[string]any{"type": "string"},
		}
	}
	return map[string]any{
		"openapi": "3.0.3",
		"info":    map[string]any{"title": "Players Demo API", "version": "1.0.0"},
		"paths": map[string]any{
			"/players": map[string]any{
				"get": map[string]any{
					"operationId": "player.list",
					"summary":     "List players",
					"parameters": []any{
						map[string]any{"name": "page", "in": "query", "schema": map[string]any{"type": "integer"}},
						map[string]any{"name": "page_size", "in": "query", "schema": map[string]any{"type": "integer"}},
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "OK", "content": jsonContent(map[string]any{
							"type": "object",
							"properties": map[string]any{
								"items": map[string]any{"type": "array", "items": playerSchema},
								"total": map[string]any{"type": "integer"},
							},
						})},
					},
				},
				"post": map[string]any{
					"operationId": "player.create",
					"summary":     "Create player",
					"requestBody": map[string]any{"required": true, "content": jsonContent(playerInput)},
					"responses": map[string]any{
						"201": map[string]any{"description": "Created", "content": jsonContent(playerSchema)},
					},
				},
			},
			"/players/{id}": map[string]any{
				"get": map[string]any{
					"operationId": "player.get",
					"summary":     "Get player",
					"parameters":  []any{idParam()},
					"responses": map[string]any{
						"200": map[string]any{"description": "OK", "content": jsonContent(playerSchema)},
					},
				},
				"put": map[string]any{
					"operationId": "player.update",
					"summary":     "Update player",
					"parameters":  []any{idParam()},
					"requestBody": map[string]any{"required": true, "content": jsonContent(playerInput)},
					"responses": map[string]any{
						"200": map[string]any{"description": "OK", "content": jsonContent(playerSchema)},
					},
				},
				"delete": map[string]any{
					"operationId": "player.delete",
					"summary":     "Delete player",
					"parameters":  []any{idParam()},
					"responses": map[string]any{
						"204": map[string]any{"description": "Deleted"},
					},
				},
			},
			"/players/{id}/kick": map[string]any{
				"post": map[string]any{
					"operationId": "player.kick",
					"summary":     "Kick player",
					"description": "Force the player offline (action operation).",
					"parameters":  []any{idParam()},
					"x-execution": "sync",
					"x-risk":      "high",
					"responses": map[string]any{
						"200": map[string]any{"description": "OK", "content": jsonContent(map[string]any{
							"type": "object",
							"properties": map[string]any{
								"success": map[string]any{"type": "boolean"},
							},
						})},
					},
				},
			},
		},
	}
}
