package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"unistore/internal/cli"
	"unistore/internal/gui"
	"unistore/internal/mcp"
	"unistore/internal/privileged"
	"unistore/internal/winauto"
)

func main() {
	winauto.UseUTF8Console()
	args := os.Args[1:]
	if len(args) >= 2 && args[0] == "service" && (args[1] == "run" || args[1] == "debug") {
		if args[1] == "run" {
			if err := privileged.RunService(); err != nil {
				fmt.Fprintln(os.Stderr, "UniStore 服务启动失败："+err.Error())
				os.Exit(1)
			}
			return
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := privileged.RunDebug(ctx); err != nil {
			fmt.Fprintln(os.Stderr, "UniStore 服务调试模式失败："+err.Error())
			os.Exit(1)
		}
		return
	}
	app := cli.New()
	if len(args) == 0 || args[0] == "gui" {
		if err := gui.Run(); err != nil {
			fmt.Fprintln(os.Stderr, "UniStore GUI 启动失败："+err.Error())
			os.Exit(1)
		}
		return
	}
	if args[0] == "mcp" {
		if err := mcp.New(app, os.Stdin, os.Stdout).Serve(context.Background()); err != nil {
			fmt.Fprintln(os.Stderr, "UniStore MCP 退出："+err.Error())
			os.Exit(1)
		}
		return
	}
	os.Exit(app.Run(args, os.Stdout))
}
