package workspace

import (
	"errors"
	"time"
)

var (
	ErrNotFound  = errors.New("workspace not found")
	ErrDuplicate = errors.New("workspace name already exists")
	ErrSort      = errors.New("unknown sort order")
)

type ValidationError map[string]string

func (ValidationError) Error() string { return "Workspace validation failed" }

type Workspace struct {
	ServiceCount  int        `json:"service_count"`
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	RootDirectory string     `json:"root_directory"`
	Icon          string     `json:"icon"`
	Color         string     `json:"color"`
	Pinned        bool       `json:"is_pinned"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	LastOpenedAt  *time.Time `json:"last_opened_at"`
}

type Changes struct {
	Name          *string `json:"name"`
	Description   *string `json:"description"`
	RootDirectory *string `json:"root_directory"`
	Icon          *string `json:"icon"`
	Color         *string `json:"color"`
	Pinned        *bool   `json:"is_pinned"`
}
