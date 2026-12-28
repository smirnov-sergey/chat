package conversation

import "errors"

var (
	ErrOwnerRequired        = errors.New("only the group owner can manage participants")
	ErrOwnerCannotLeave     = errors.New("group owner cannot leave")
	ErrMemberLimit          = errors.New("group cannot contain more than 50 participants")
	ErrNotFound             = errors.New("conversation not found")
	ErrInvalidCursor        = errors.New("message cursor must be a positive integer")
	ErrInvalidAfterCursor   = errors.New("message cursor must be a non-negative integer")
	ErrInvalidListCursor    = errors.New("invalid conversation list cursor")
	ErrAlreadyExists        = errors.New("conversation already exists")
	ErrInvalidParticipants  = errors.New("direct conversation requires two distinct positive user IDs")
	ErrInvalidGroupInvitees = errors.New("group requires 1 to 49 distinct invitees other than its owner")

	ErrClientMessageIDConflict     = errors.New("client message ID already used with different content")
	ErrMessageTextRequired         = errors.New("message text is required without a file")
	ErrMessageCommitUnknown        = errors.New("message commit outcome is unknown")
	ErrMessageDeleted              = errors.New("message deleted")
	ErrInvalidMessageDeletionScope = errors.New("invalid message deletion scope")
	ErrMessageFileNotFound         = errors.New("message file not found")

	ErrInvitationNotFound        = errors.New("group invitation not found")
	ErrInvalidInviteeList        = errors.New("invitee list must contain 1 to 50 usernames")
	ErrInvitationAlreadyAnswered = errors.New("group invitation has already been answered")
	ErrInvalidInvitationResponse = errors.New("group invitation response must be accepted or declined")
)
