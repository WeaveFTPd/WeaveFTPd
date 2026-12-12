package zipscript

import (
	"fmt"
	"path"
	"strings"
)

// ValidateAuxiliaryUpload runs even outside race sections (including archives).
// SFV entries, ignored types and nocheck paths cannot bypass an enabled policy.
func ValidateAuxiliaryUpload(cfg Config, dirPath, fileName string) error {
	if !cfg.Enabled {
		return nil
	}
	fullPath := path.Clean(path.Join("/", dirPath, fileName))
	parts := strings.Split(strings.Trim(fullPath, "/"), "/")
	for i, part := range parts[:len(parts)-1] {
		var policy AuxiliaryUploadConfig
		var defaults []string
		var label string
		switch strings.ToLower(part) {
		case "sample", "samples":
			policy, label = cfg.SampleCheck, "Sample"
			defaults = []string{"mp4", "mkv", "avi", "mpg", "mpeg", "m2ts", "ts", "vob", "wmv", "mov", "webm", "m4v", "divx"}
		case "proof", "proofs":
			policy, label = cfg.ProofCheck, "Proof"
			defaults = []string{"jpg", "jpeg", "png", "gif", "webp", "bmp"}
		default:
			continue
		}
		if !policy.Enabled {
			continue
		}
		if !policy.AllowSubdirs && i != len(parts)-2 {
			return fmt.Errorf("zipscript: uploads into subdirectories of %s are not allowed", label)
		}
		ext := strings.ToLower(strings.TrimPrefix(path.Ext(fullPath), "."))
		allowed := policy.AllowedExtensions
		if allowed == nil {
			allowed = defaults
		}
		found := false
		for _, item := range allowed {
			if ext != "" && ext == strings.ToLower(strings.TrimPrefix(strings.TrimSpace(item), ".")) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("zipscript: file type %q is not allowed in %s", ext, label)
		}
	}
	return nil
}
