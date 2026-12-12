package controller

import (
	"encoding/json"

	"l4d2-manager-next/logic"
)

// Decode through an explicit allowlist. Older records have no library at all.
func storedDeletedLibrary(value any) *logic.DeletedMapLibrary {
	if value == nil {
		return nil
	}
	data, err := json.Marshal(value)
	var lib logic.DeletedMapLibrary
	if err != nil || json.Unmarshal(data, &lib) != nil || lib.GroupID == "" || lib.GroupSize < 1 {
		return nil
	}
	switch lib.Role {
	case "single", "main", "dependency", "shared":
		return &lib
	default:
		return nil
	}
}
