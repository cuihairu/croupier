package configexplorer

// BindingDTO is the API shape of a config source binding (config is already redacted).
type BindingDTO struct {
	ID        uint   `json:"id"`
	GameID    string `json:"gameId"`
	Env       string `json:"env"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Config    string `json:"config"`
	Writable  bool   `json:"writable"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// BindingUpsertRequest creates or updates a binding.
type BindingUpsertRequest struct {
	ID     uint   `json:"id"`
	GameID string `json:"gameId"`
	Env    string `json:"env"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Config string `json:"config"`
}

// EntryDTO mirrors configsource.Entry (keeping the lowerCamelCase contract).
type EntryDTO struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Dir     bool   `json:"dir"`
	Size    int64  `json:"size"`
	ModTime string `json:"modTime,omitempty"`
}

// FileResponse is the file content; binary formats (xlsx etc.) travel as base64.
type FileResponse struct {
	Path     string `json:"path"`
	Format   string `json:"format"`           // inferred from extension: json/csv/xlsx/lua/python/...
	Text     string `json:"text,omitempty"`   // text content (text formats)
	Base64   string `json:"base64,omitempty"` // binary content (xlsx etc.)
	Size     int64  `json:"size"`
	Writable bool   `json:"writable"`
}

// WriteRequest is the emergency edit payload.
type WriteRequest struct {
	SourceID uint   `json:"sourceId"`
	Path     string `json:"path"`
	Content  string `json:"content"` // text write-back (binary editing not supported)
	Reason   string `json:"reason"`  // emergency reason (required, recorded in audit)
}
