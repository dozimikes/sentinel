package auth

import "fmt"

// Role represents an RBAC role.
type Role string

const (
	RoleAdmin    Role = "admin"
	RoleOperator Role = "operator"
	RoleViewer   Role = "viewer"
)

// Permission is a discrete capability within the system.
type Permission string

const (
	PermCameraList    Permission = "camera:list"
	PermCameraCreate  Permission = "camera:create"
	PermCameraDelete  Permission = "camera:delete"
	PermCameraEnable  Permission = "camera:enable"
	PermStreamView    Permission = "stream:view"
	PermRecordingList Permission = "recording:list"
	PermRecordingRead Permission = "recording:read"
	PermEventList     Permission = "event:list"
	PermPTZControl    Permission = "ptz:control"
	PermUserManage    Permission = "user:manage"
	PermAlertConfig   Permission = "alert:config"
	PermMetrics       Permission = "metrics:read"
)

var rolePermissions = map[Role][]Permission{
	RoleViewer: {
		PermCameraList,
		PermStreamView,
		PermRecordingList,
		PermEventList,
	},
	RoleOperator: {
		PermCameraList,
		PermCameraEnable,
		PermStreamView,
		PermRecordingList,
		PermRecordingRead,
		PermEventList,
		PermPTZControl,
		PermAlertConfig,
	},
	RoleAdmin: {
		PermCameraList,
		PermCameraCreate,
		PermCameraDelete,
		PermCameraEnable,
		PermStreamView,
		PermRecordingList,
		PermRecordingRead,
		PermEventList,
		PermPTZControl,
		PermUserManage,
		PermAlertConfig,
		PermMetrics,
	},
}

// HasPermission returns true when role grants the requested permission.
func HasPermission(role Role, perm Permission) bool {
	for _, p := range rolePermissions[role] {
		if p == perm {
			return true
		}
	}
	return false
}

// RequirePermission checks that claims grant perm.
func RequirePermission(claims *Claims, perm Permission) error {
	if claims == nil {
		return fmt.Errorf("auth: unauthenticated")
	}
	if !HasPermission(Role(claims.Role), perm) {
		return fmt.Errorf("auth: role %q lacks permission %q", claims.Role, perm)
	}
	return nil
}

// ValidRole returns true if r is a known role.
func ValidRole(r string) bool {
	switch Role(r) {
	case RoleAdmin, RoleOperator, RoleViewer:
		return true
	}
	return false
}
