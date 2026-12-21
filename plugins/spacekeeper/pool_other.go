//go:build !linux

package spacekeeper

import (
	"fmt"
	"time"
	"weaveftpd/internal/plugin"
)

func (*archivePool) compare(*Handler, plugin.SlaveState, time.Time) (string, error) {
	return "", fmt.Errorf("archive_pool requires a local Linux slave")
}
