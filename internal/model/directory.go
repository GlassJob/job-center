package model

import "time"

type Directory struct {
	ID        string    `json:"id" gorm:"column:id;primaryKey"`
	Name      string    `json:"name" gorm:"column:name"`
	ParentID  *string   `json:"parent_id" gorm:"column:parent_id"`
	ServiceID *string   `json:"service_id" gorm:"column:service_id"`
	ScopeKey  string    `json:"-" gorm:"column:scope_key"`
	ParentKey string    `json:"-" gorm:"column:parent_key"`
	CreatedAt time.Time `json:"created_at" gorm:"column:created_at"`
	UpdatedAt time.Time `json:"updated_at" gorm:"column:updated_at"`
	Path      string    `json:"path" gorm:"-"`
}

func (Directory) TableName() string { return "directories" }

// DirectoryPaths 用父链拼出「京东/海外仓」。环上的节点只保留自己的名称。
func DirectoryPaths(dirs []Directory) map[string]string {
	byID := make(map[string]Directory, len(dirs))
	for _, d := range dirs {
		byID[d.ID] = d
	}
	cache := map[string]string{}
	var walk func(id string, seen map[string]struct{}) string
	walk = func(id string, seen map[string]struct{}) string {
		if p, ok := cache[id]; ok {
			return p
		}
		d, ok := byID[id]
		if !ok {
			return ""
		}
		if _, loop := seen[id]; loop {
			cache[id] = d.Name
			return d.Name
		}
		seen[id] = struct{}{}
		name := d.Name
		if d.ParentID != nil && *d.ParentID != "" {
			if parent := walk(*d.ParentID, seen); parent != "" {
				name = parent + "/" + name
			}
		}
		cache[id] = name
		return name
	}
	out := make(map[string]string, len(byID))
	for id := range byID {
		out[id] = walk(id, map[string]struct{}{})
	}
	return out
}
