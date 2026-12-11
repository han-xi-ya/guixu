//go:build !windows

// 非 Windows：作业对象是 Win32 概念，此处留空实现供跨平台编译，
// 调用方（全在 _windows 文件里）实际不会走到。
package procjob

type Job struct{}

func Start() (*Job, error) { return &Job{}, nil }
func (j *Job) Assign(uint32) error { return nil }
func (j *Job) Close() error { return nil }
