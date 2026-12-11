package main

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Never repeat a mutation to infer its outcome. Read current-user registration
// even when the deployment command failed or its deadline expired.
func packageReadback(ctx context.Context, p windowsPackage, commandErr error, query func(context.Context, windowsPackage) (packageSnapshot, error)) (packageSnapshot, error) {
	check, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	s, err := query(check, p)
	if err != nil {
		return s, errors.Join(commandErr, fmt.Errorf("操作后无法确认注册状态：%w", err))
	}
	if commandErr != nil {
		state := "未检测到目标包注册"
		if s.Family != "" || s.Version != "" {
			state = fmt.Sprintf("包族 %s，版本 %s", s.Family, s.Version)
		}
		return s, fmt.Errorf("系统操作返回错误：%w；当前用户回读：%s", commandErr, state)
	}
	return s, nil
}
