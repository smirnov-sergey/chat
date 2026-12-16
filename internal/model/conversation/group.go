package conversation

type Group struct {
	Conversation
	OwnerUserID int64
	Name        string
}

type GroupMember struct {
	UserID   int64
	Username string
}
