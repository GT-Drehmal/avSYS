package v1alpha1

import "strings"

// ByAccount says whether the game knows players by their Mojang account:
// unless its settings turn online-mode off. A server that does not has
// UUIDs of its own making, and its lists go by name.
func (s *MinecraftServerSpec) ByAccount() bool {
	return !strings.EqualFold(strings.TrimSpace(s.Properties["online-mode"]), "false")
}

// PlayerUUID is the account of a player Ops or Whitelist names, as
// PlayerUUIDs has it, or "" where it is not known or not used.
func (s *MinecraftServerSpec) PlayerUUID(name string) string {
	if !s.ByAccount() {
		return ""
	}
	return s.PlayerUUIDs[strings.ToLower(name)]
}
