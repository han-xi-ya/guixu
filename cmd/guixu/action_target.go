package main

import (
	"errors"

	"guixu/internal/engine"
)

// Only address a specific PID, including when external instances are allowed.
func actionTarget(instances []engine.Instance, external bool) (uint32, error) {
	var own uint32
	for _, p := range instances {
		if !p.PathKnown || p.PID == 0 {
			return 0, errors.New("实例身份未确认，不投递动作")
		}
		if p.Ours {
			if own != 0 {
				return 0, errors.New("有多个托管实例，不能确定投递对象")
			}
			own = p.PID
		}
	}
	if own != 0 {
		return own, nil
	}
	if external && len(instances) == 1 {
		return instances[0].PID, nil
	}
	return 0, errors.New("没有唯一且允许投递的实例")
}
