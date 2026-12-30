package server

import (
	"context"
	"errors"
)

var (
	ErrRepoNotFound  = errors.New("repository not found")
	ErrRepoAmbiguous = errors.New("multiple repositories share owner/name")
)

// Catalog is a thin compatibility facade over the logical repository registry.
type Catalog struct {
	repos *RepoManager
}

func NewCatalog(repos *RepoManager) *Catalog {
	return &Catalog{repos: repos}
}

// Invalidate is kept for call sites that previously invalidated the cloud scan
// cache. The logical registry is always live and discovery updates it eagerly.
func (c *Catalog) Invalidate() {}

func (c *Catalog) Resolve(ctx context.Context, owner, name string) (*LocalRepoMeta, error) {
	return c.repos.Resolve(ctx, owner, name)
}

func (c *Catalog) List(ctx context.Context) ([]*LocalRepoMeta, error) {
	_ = ctx
	return c.repos.metasSorted(), nil
}
