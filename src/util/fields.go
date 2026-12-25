package util

// Names of the request fields that a Problem can be about, sent to the client in
// Problem.Field. They have to match the names in the protos, because clients use
// them to find the input that has the problem.
//
// Only use these for problems. The keys in the database are separate, even if
// most of them have the same name.
const (
	FieldAlias       = "alias"
	FieldFirstName   = "first_name"
	FieldLastName    = "last_name"
	FieldPassword    = "password"
	FieldPrivileges  = "privileges"
	FieldSessionUUID = "session_uuid"
	FieldState       = "state"
	FieldUserCode    = "user_code"
	FieldUsername    = "username"
	FieldUserUUID    = "user_uuid"
)
