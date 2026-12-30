package config

type Project struct {
	ID      string
	Fields  map[string]string
	Exclude []string
	Protect []string
}

func (p Project) Get(key string) string { return p.Fields[key] }
func (p Project) Enabled() bool         { return p.Fields["enabled"] != "false" }

type Document struct {
	Global   map[string]string
	Projects []Project
	Raw      string
	Revision string
}

func (d *Document) Project(id string) (Project, bool) {
	for _, p := range d.Projects {
		if p.ID == id {
			return p, true
		}
	}
	return Project{}, false
}

type Patch struct {
	Revision      string              `json:"revision"`
	Global        map[string]any      `json:"global,omitempty"`
	Project       *ProjectPatch       `json:"project,omitempty"`
	DeleteProject *DeleteProjectPatch `json:"deleteProject,omitempty"`
}
type DeleteProjectPatch struct {
	ID           string `json:"id"`
	Confirmation string `json:"confirmation"`
}
type ProjectPatch struct {
	ID        string    `json:"id,omitempty"`
	Name      *string   `json:"name,omitempty"`
	Source    *string   `json:"source,omitempty"`
	Type      *string   `json:"type,omitempty"`
	Enabled   *bool     `json:"enabled,omitempty"`
	Heuristic *bool     `json:"heuristic,omitempty"`
	Excludes  *[]string `json:"excludes,omitempty"`
	Protects  *[]string `json:"protects,omitempty"`
}
type SaveResult struct {
	Revision  string `json:"revision"`
	ProjectID string `json:"projectId,omitempty"`
	Message   string `json:"message"`
}
