package cli

import (
	"context"
	"io"
	"strings"

	"unistore/internal/cleanup"
)

func (a *App) toolchainList(ctx context.Context, w io.Writer) int {
	rows := a.Toolchains.List(ctx)
	return a.ok(w, "toolchain-list", map[string]any{"toolchains": rows, "count": len(rows)})
}

func (a *App) toolchainUpgrade(ctx context.Context, w io.Writer, args []string) int {
	fs := newFlags("toolchain-upgrade")
	id := fs.String("id", "", "tool id: rust,go,python,pip,uv,node,npm,bun,opencode,claude")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "toolchain-upgrade", err)
	}
	if strings.TrimSpace(*id) == "" {
		return a.fail(w, "toolchain-upgrade", cleanup.NewError("INVALID_ARGUMENT", "缺少 --id"))
	}
	res, err := a.Toolchains.Upgrade(ctx, *id)
	if err != nil {
		return a.fail(w, "toolchain-upgrade", cleanup.NewError("TOOLCHAIN_UPGRADE_FAILED", err.Error()))
	}
	return a.ok(w, "toolchain-upgrade", res)
}
