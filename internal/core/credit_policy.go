package core

import (
	"path"
	"strings"
)

type CreditRule struct {
	Path        string `yaml:"path"`
	UploadRatio *int   `yaml:"upload_ratio"`
	Freeleech   bool   `yaml:"freeleech"`
}

// The most specific section wins; /MP3 must not match /MP3-OTHER.
func (c *Config) creditRule(filePath string) CreditRule {
	var selected CreditRule
	if c == nil {
		return selected
	}
	c.rehashMu.RLock()
	defer c.rehashMu.RUnlock()
	p := path.Clean("/" + strings.TrimLeft(filePath, "/"))
	for _, r := range c.CreditRules {
		root := path.Clean(r.Path)
		if (root == "/" || p == root || strings.HasPrefix(p, root+"/")) && len(root) > len(selected.Path) {
			selected = r
			selected.Path = root
		}
	}
	return selected
}

func (s *Session) accountUpload(filePath string, n int64) {
	if n <= 0 {
		return
	}
	rule := s.Config.creditRule(filePath)
	s.User.UpdateStatsWithUploadRatio(n, true, !isSpeedtestPath(filePath), rule.UploadRatio)
}

func (s *Session) downloadIsFree(filePath string) bool {
	return isSpeedtestPath(filePath) || s.Config.creditRule(filePath).Freeleech
}
