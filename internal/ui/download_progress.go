package ui

import (
	"context"
	"fmt"
	"sync"

	"github.com/vivaui/viva/ui"
)

// DownloadProgress holds only the latest sample for one transfer, not a queue of chunks.
type DownloadProgress struct {
	mu              sync.Mutex
	done, total     int64
	reported, dirty bool
	ctx             context.Context
	cancel          context.CancelFunc
}

func (p *DownloadProgress) Context() context.Context { return p.ctx }

// Percent 是最新采样的整数进度（未报到或总量未知给 0）；封顶 99 由消费方按
// "完成=已落位"的事实判，这里只换算不装样子。
func (p *DownloadProgress) Percent() int {
	p.mu.Lock()
	done, total, reported := p.done, p.total, p.reported
	p.mu.Unlock()
	if !reported || total <= 0 {
		return 0
	}
	return int(float64(done) / float64(total) * 100)
}

// Report returns true when a frame needs scheduling. A mirror starts again at zero.
func (p *DownloadProgress) Report(done, total int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	wake := !p.dirty
	p.done, p.total, p.reported, p.dirty = done, total, true, true
	return wake
}

func (p *DownloadProgress) View(c ui.C) {
	if p == nil {
		return
	}
	p.mu.Lock()
	done, total, reported := p.done, p.total, p.reported
	p.dirty = false
	p.mu.Unlock()
	if !reported {
		ui.Text(c, "等待下载进度…")
		ui.Progress(c, 0).Label("下载进度").Indeterminate().FillWidth()
		return
	}
	if total <= 0 {
		ui.Text(c, "已接收 "+humanBytes(done)+" · 总大小未知")
		ui.Progress(c, 0).Label("下载进度").Indeterminate().FillWidth()
		return
	}
	pct := min(99, int(float64(done)/float64(total)*100))
	if done >= total {
		ui.Text(c, "已接收 "+humanBytes(done)+" · 等待任务完成")
	} else {
		ui.Text(c, fmt.Sprintf("已接收 %s / %s · %d%%", humanBytes(done), humanBytes(total), pct))
	}
	ui.Progress(c, float32(pct)/100).Label("下载进度").FillWidth()
}
