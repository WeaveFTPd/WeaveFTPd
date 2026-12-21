package admincommander

import (
	"fmt"
	"regexp"
	"strings"
)

var staffGroupName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func (p *Plugin) checkGroupCommand(fields []string) error {
	var group string
	switch fields[0] {
	case "GADDUSER":
		if len(fields) < 4 {
			return fmt.Errorf("usage: !site gadduser <user> <password> <group> [ident@ip]")
		}
		group = fields[3]
		if !p.addGroups[strings.ToUpper(group)] {
			return fmt.Errorf("group not allowed for GADDUSER")
		}
	case "ADDAFFIL":
		if len(fields) != 2 {
			return fmt.Errorf("usage: !site addaffil <group>")
		}
		group = fields[1]
	}
	if !staffGroupName.MatchString(group) {
		return fmt.Errorf("invalid group")
	}
	switch strings.ToUpper(group) {
	case "ADMIN", "SITEOP", "STAFF", "NUKERS", "WEAVEFTPD":
		return fmt.Errorf("protected group")
	}
	return nil
}
