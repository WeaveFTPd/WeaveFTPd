package spacekeeper

import (
	"path"
	"strings"
	"time"

	"weaveftpd/internal/plugin"
)

// previewRule never starts workers, marks inflight paths or calls a mutating
// bridge method. The external archiver can keep running during observation.
func (h *Handler) previewRule(r rule, state plugin.SlaveState, now time.Time, active []string) {
	action := strings.ToLower(r.Action)
	if (action != "archive_oldest" || !h.enableArchive) && (action != "delete_oldest" || !h.enableFreeSpace) {
		return
	}
	free := effectiveFreeBytes(r, state)
	if free >= r.TriggerFreeBytes {
		h.logf("DRY-RUN rule %q: free=%d trigger=%d, no action needed", r.Name, free, r.TriggerFreeBytes)
		return
	}
	blocked := map[string]struct{}{}
	for i := 0; i < r.MaxActions && free < r.TargetFreeBytes; i++ {
		cand, ok := h.findOldestCandidateWithBlocked(r, now, active, blocked)
		if !ok {
			h.logf("DRY-RUN rule %q: no more eligible candidates", r.Name)
			break
		}
		blocked[cand.Path] = struct{}{}
		if action == "archive_oldest" {
			plan, err := h.chooseArchiveTarget(r, cand)
			if err != nil {
				h.logf("DRY-RUN rule %q: cannot plan %s: %v", r.Name, cand.Path, err)
				continue
			}
			for _, victim := range plan.Victims {
				h.logf("DRY-RUN rule %q: would delete target %s on %s (%d bytes)", r.Name, victim.Path, plan.SlaveName, victim.Bytes)
			}
			h.logf("DRY-RUN rule %q: would archive %s -> %s, target_slave=%q bytes=%d; physical disk chosen by routing, not verified here", r.Name, cand.Path, path.Join(archiveDestinationDir(r, cand.ModTime), path.Base(cand.Path)), plan.SlaveName, cand.Bytes)
		} else {
			h.logf("DRY-RUN rule %q: would delete %s (%d bytes)", r.Name, cand.Path, cand.Bytes)
		}
		free += cand.Bytes
	}
}
