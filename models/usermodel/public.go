// Package usermodel provides user account models and operations for the Weblens system.
package usermodel

// PublicUserName is the username used for public access.
const PublicUserName = "PUBLIC"

// UnknownUserName is the username used for unknown users.
const UnknownUserName = "UNKNOWN"

// SystemUserName is the username used for internal system operations.
const SystemUserName = "WEBLENS"

var publicUser = User{
	Username:  PublicUserName,
	UserPerms: UserPermissionPublic,
}

// GetPublicUser returns the shared public user instance.
func GetPublicUser() *User {
	return &publicUser
}

var unknownUser = User{
	Username:  UnknownUserName,
	UserPerms: UserPermissionPublic,
}

// GetUnknownUser returns the shared unknown user instance.
func GetUnknownUser() *User {
	return &unknownUser
}
