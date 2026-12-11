package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/vivaui/viva/app"
	"guixu/internal/dataroot"
)

func startPiikCLI(root, version string) error {
	if root == "" {
		root = dataroot.Root()
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("解析 Piik 数据根：%w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return piikForeground(ctx, root, version, os.Stdout, piikLaunchAt, piikProbe, app.OpenURL)
}

func piikForeground(ctx context.Context, root, version string, out io.Writer,
	launch func(context.Context, uint16, string, string) (*piikChild, error),
	probe func(context.Context, uint16, uint32) bool,
	openURL func(string) error) error {
	life, cancel := context.WithCancel(ctx)
	defer cancel()
	p, err := launch(life, 8787, root, version)
	if p != nil {
		defer func() {
			cancel()
			p.input.Close()
			<-p.exited
		}()
	}
	if err != nil {
		return err
	}
	ready, done := context.WithTimeout(life, 15*time.Second)
	err = piikWait(ready, p.exited, func(c context.Context) bool { return probe(c, p.port, p.pid) })
	done()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("Piik 未就绪：%w", err)
	}
	if _, err := fmt.Fprintf(out, "Piik 本机服务已就绪：http://%s/（PID %d）；按 Ctrl+C 停止\n", piikAddress(p.port), p.pid); err != nil {
		return err
	}
	if err := openURL("http://" + piikAddress(p.port) + "/"); err != nil {
		fmt.Fprintf(out, "自动打开管理页失败：%v（可手动访问上面的地址）\n", err)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.exited:
		return ctx.Err()
	}
}
