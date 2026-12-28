package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/model/user"
	"chat/internal/validation"
)

const groupInviteTokenLength = 32

type ConversationUsers interface {
	GetByUsername(ctx context.Context, username string) (*user.User, error)
	GetIDsByUsernames(ctx context.Context, usernames []string) ([]int64, error)
}

type ConversationRepository interface {
	ListByUser(ctx context.Context, currentUserID int64) ([]conversation.ListItem, error)
	ListPageByUser(ctx context.Context, currentUserID int64, before *conversation.ListCursor) (*conversation.ListPage, error)
	ListPendingGroupInvitations(ctx context.Context, currentUserID int64) ([]conversation.GroupInvitation, error)
	GetByIDForUser(ctx context.Context, conversationID, currentUserID int64) (*conversation.Conversation, error)
	GetDirectByUsers(ctx context.Context, firstUserID, secondUserID int64) (*conversation.Conversation, error)
	GetPersonalByUser(ctx context.Context, userID int64) (*conversation.Conversation, error)
	GetGroupByIDForUser(ctx context.Context, conversationID, currentUserID int64) (*conversation.Group, error)
	ListGroupMembersForOwner(ctx context.Context, conversationID, ownerID int64) ([]conversation.GroupMember, error)
}

type ConversationDirectStore interface {
	Create(ctx context.Context, firstUserID, secondUserID int64, createdAt time.Time) (*conversation.Conversation, error)
}

type ConversationPersonalStore interface {
	Create(ctx context.Context, userID int64, createdAt time.Time) (*conversation.Conversation, error)
}

type ConversationGroupStore interface {
	Create(ctx context.Context, name string, ownerUserID int64, inviteeIDs []int64, createdAt time.Time) (*conversation.Group, error)
	Rename(ctx context.Context, conversationID, currentUserID int64, name string) (*conversation.GroupResult, error)
	TransferOwnership(ctx context.Context, conversationID, currentUserID, newOwnerUserID int64) (*conversation.Group, error)
	CreateInvitations(ctx context.Context, conversationID, currentUserID int64, userIDs []int64, createdAt time.Time) error
	RemoveMember(ctx context.Context, conversationID, currentUserID, memberUserID int64) ([]int64, error)
	SetInviteTokenHash(ctx context.Context, conversationID, currentUserID int64, tokenHash []byte) error
	JoinByInvite(ctx context.Context, currentUserID int64, tokenHash []byte) (*conversation.GroupResult, error)
	RespondToInvitation(ctx context.Context, conversationID, currentUserID int64, response conversation.InvitationStatus) ([]int64, error)
}

type ConversationSubscriptions interface {
	Revoke(conversationID, userID int64)
	Notify(conversationID int64)
	NotifyLists(userIDs []int64)
}

type ConversationService struct {
	users         ConversationUsers
	repository    ConversationRepository
	directStore   ConversationDirectStore
	personalStore ConversationPersonalStore
	groupStore    ConversationGroupStore
	subscriptions ConversationSubscriptions
}

func NewConversationService(
	users ConversationUsers,
	repository ConversationRepository,
	directStore ConversationDirectStore,
	personalStore ConversationPersonalStore,
	groupStore ConversationGroupStore,
	subscriptions ConversationSubscriptions,
) *ConversationService {
	return &ConversationService{
		users:         users,
		repository:    repository,
		directStore:   directStore,
		personalStore: personalStore,
		groupStore:    groupStore,
		subscriptions: subscriptions,
	}
}

func (s *ConversationService) ListByUser(ctx context.Context, currentUserID int64) ([]conversation.ListItem, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if currentUserID <= 0 {
		return nil, user.ErrNotFound
	}

	conversations, err := s.repository.ListByUser(ctx, currentUserID)
	if err != nil {
		return nil, fmt.Errorf("list user conversations: %w", err)
	}

	return conversations, nil
}

func (s *ConversationService) ListPageByUser(ctx context.Context, currentUserID int64, before *conversation.ListCursor) (*conversation.ListPage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if currentUserID <= 0 {
		return nil, user.ErrNotFound
	}

	if before != nil && (before.ID <= 0 || before.ActivityAt.IsZero()) {
		return nil, conversation.ErrInvalidListCursor
	}

	page, err := s.repository.ListPageByUser(ctx, currentUserID, before)
	if err != nil {
		return nil, fmt.Errorf("list user conversations page: %w", err)
	}

	return page, nil
}

func (s *ConversationService) GetByID(ctx context.Context, conversationID, currentUserID int64) (*conversation.Conversation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if conversationID <= 0 || currentUserID <= 0 {
		return nil, conversation.ErrNotFound
	}

	c, err := s.repository.GetByIDForUser(ctx, conversationID, currentUserID)
	if err != nil {
		return nil, fmt.Errorf("get conversation for user: %w", err)
	}

	return c, nil
}

func (s *ConversationService) GetGroupByID(ctx context.Context, conversationID, currentUserID int64) (*conversation.Group, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if conversationID <= 0 || currentUserID <= 0 {
		return nil, conversation.ErrNotFound
	}

	group, err := s.repository.GetGroupByIDForUser(ctx, conversationID, currentUserID)
	if err != nil {
		return nil, fmt.Errorf("get group conversation for user: %w", err)
	}

	return group, nil
}

func (s *ConversationService) ListGroupMembers(ctx context.Context, conversationID, currentUserID int64) ([]conversation.GroupMember, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if conversationID <= 0 || currentUserID <= 0 {
		return nil, conversation.ErrNotFound
	}

	return s.repository.ListGroupMembersForOwner(ctx, conversationID, currentUserID)
}

func (s *ConversationService) CreateDirect(ctx context.Context, currentUserID int64, recipientUsername string) (*conversation.Conversation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if currentUserID <= 0 {
		return nil, conversation.ErrInvalidParticipants
	}

	recipientUsername = normalizeUsername(recipientUsername)
	if err := validation.ValidateUsername(recipientUsername); err != nil {
		return nil, err
	}

	recipient, err := s.users.GetByUsername(ctx, recipientUsername)
	if err != nil {
		return nil, fmt.Errorf("find conversation user: %w", err)
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if currentUserID == recipient.ID {
		return nil, conversation.ErrInvalidParticipants
	}

	c, err := s.directStore.Create(ctx, currentUserID, recipient.ID, time.Now().UTC())
	if errors.Is(err, conversation.ErrAlreadyExists) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		c, err = s.repository.GetDirectByUsers(ctx, currentUserID, recipient.ID)
		if err != nil {
			return nil, fmt.Errorf("get existing direct conversation: %w", err)
		}

		return c, nil
	}

	if err != nil {
		return nil, fmt.Errorf("create direct conversation: %w", err)
	}

	s.subscriptions.NotifyLists([]int64{currentUserID, recipient.ID})
	return c, nil
}

func (s *ConversationService) CreatePersonal(ctx context.Context, currentUserID int64) (*conversation.Conversation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if currentUserID <= 0 {
		return nil, user.ErrNotFound
	}

	c, err := s.personalStore.Create(ctx, currentUserID, time.Now().UTC())
	if errors.Is(err, conversation.ErrAlreadyExists) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		c, err = s.repository.GetPersonalByUser(ctx, currentUserID)
		if err != nil {
			return nil, fmt.Errorf("get existing personal conversation: %w", err)
		}

		return c, nil
	}

	if err != nil {
		return nil, fmt.Errorf("create personal conversation: %w", err)
	}

	s.subscriptions.NotifyLists([]int64{currentUserID})
	return c, nil
}

func (s *ConversationService) CreateGroup(ctx context.Context, currentUserID int64, name string, usernames []string) (*conversation.Group, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if currentUserID <= 0 {
		return nil, user.ErrNotFound
	}

	name = strings.TrimSpace(name)
	if err := validation.ValidateConversationGroupName(name); err != nil {
		return nil, err
	}

	if len(usernames) < 1 || len(usernames) > 49 {
		return nil, conversation.ErrInvalidGroupInvitees
	}

	normalized := make([]string, len(usernames))
	seenUsernames := make(map[string]struct{}, len(usernames))
	for i, username := range usernames {
		username = normalizeUsername(username)
		if err := validation.ValidateUsername(username); err != nil {
			return nil, err
		}

		if _, exists := seenUsernames[username]; exists {
			return nil, conversation.ErrInvalidGroupInvitees
		}

		seenUsernames[username] = struct{}{}
		normalized[i] = username
	}

	inviteeIDs, err := s.users.GetIDsByUsernames(ctx, normalized)
	if err != nil {
		return nil, fmt.Errorf("find group invitees: %w", err)
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if len(inviteeIDs) != len(normalized) {
		return nil, user.ErrNotFound
	}

	if slices.Contains(inviteeIDs, currentUserID) {
		return nil, conversation.ErrInvalidGroupInvitees
	}

	group, err := s.groupStore.Create(ctx, name, currentUserID, inviteeIDs, time.Now().UTC())
	if err != nil {
		return nil, fmt.Errorf("create group conversation: %w", err)
	}

	s.subscriptions.NotifyLists([]int64{currentUserID})
	return group, nil
}

func (s *ConversationService) RenameGroup(ctx context.Context, conversationID, currentUserID int64, name string) (*conversation.Group, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if conversationID <= 0 || currentUserID <= 0 {
		return nil, conversation.ErrNotFound
	}

	name = strings.TrimSpace(name)
	if err := validation.ValidateConversationGroupName(name); err != nil {
		return nil, err
	}

	result, err := s.groupStore.Rename(ctx, conversationID, currentUserID, name)
	if err != nil {
		return nil, fmt.Errorf("rename group: %w", err)
	}

	if len(result.UserIDs) > 0 {
		s.subscriptions.NotifyLists(result.UserIDs)
	}

	return result.Group, nil
}

func (s *ConversationService) TransferGroupOwnership(ctx context.Context, conversationID, currentUserID, newOwnerUserID int64) (*conversation.Group, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if conversationID <= 0 || currentUserID <= 0 || newOwnerUserID <= 0 {
		return nil, conversation.ErrNotFound
	}

	group, err := s.groupStore.TransferOwnership(ctx, conversationID, currentUserID, newOwnerUserID)
	if err != nil {
		return nil, fmt.Errorf("transfer group ownership: %w", err)
	}

	return group, nil
}

func (s *ConversationService) CreateInvitations(ctx context.Context, conversationID, currentUserID int64, usernames []string) error {
	group, err := s.GetGroupByID(ctx, conversationID, currentUserID)
	if err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if group.OwnerUserID != currentUserID {
		return conversation.ErrOwnerRequired
	}

	if len(usernames) < 1 || len(usernames) > 50 {
		return conversation.ErrInvalidInviteeList
	}

	normalized := make([]string, 0, len(usernames))
	seen := make(map[string]struct{}, len(usernames))

	for _, username := range usernames {
		username = normalizeUsername(username)
		if err := validation.ValidateUsername(username); err != nil {
			return err
		}

		if _, exists := seen[username]; exists {
			continue
		}

		seen[username] = struct{}{}
		normalized = append(normalized, username)
	}

	userIDs, err := s.users.GetIDsByUsernames(ctx, normalized)
	if err != nil {
		return fmt.Errorf("find group invitees: %w", err)
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if len(userIDs) != len(normalized) {
		return user.ErrNotFound
	}

	if err := s.groupStore.CreateInvitations(ctx, conversationID, currentUserID, userIDs, time.Now().UTC()); err != nil {
		return fmt.Errorf("create group invitations: %w", err)
	}

	return nil
}

func (s *ConversationService) RemoveMember(ctx context.Context, conversationID, currentUserID, memberUserID int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if conversationID <= 0 || currentUserID <= 0 || memberUserID <= 0 {
		return conversation.ErrNotFound
	}

	remainingMemberIDs, err := s.groupStore.RemoveMember(ctx, conversationID, currentUserID, memberUserID)
	if err != nil {
		return fmt.Errorf("remove group member: %w", err)
	}

	s.subscriptions.Revoke(conversationID, memberUserID)

	if len(remainingMemberIDs) > 0 {
		s.subscriptions.Notify(conversationID)
	}

	s.subscriptions.NotifyLists(append(remainingMemberIDs, memberUserID))

	return nil
}

func (s *ConversationService) CreateGroupInvite(ctx context.Context, conversationID, currentUserID int64) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var rawToken [groupInviteTokenLength]byte
	rand.Read(rawToken[:])
	hash := sha256.Sum256(rawToken[:])
	if err := s.groupStore.SetInviteTokenHash(ctx, conversationID, currentUserID, hash[:]); err != nil {
		return "", fmt.Errorf("create group invite: %w", err)
	}

	return base64.RawURLEncoding.EncodeToString(rawToken[:]), nil
}

func (s *ConversationService) RevokeGroupInvite(ctx context.Context, conversationID, currentUserID int64) error {
	if err := s.groupStore.SetInviteTokenHash(ctx, conversationID, currentUserID, nil); err != nil {
		return fmt.Errorf("revoke group invite: %w", err)
	}

	return nil
}

func (s *ConversationService) JoinByInvite(ctx context.Context, currentUserID int64, token string) (*conversation.Group, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if currentUserID <= 0 || len(token) != base64.RawURLEncoding.EncodedLen(groupInviteTokenLength) {
		return nil, conversation.ErrNotFound
	}

	rawToken, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(rawToken) != groupInviteTokenLength {
		return nil, conversation.ErrNotFound
	}

	hash := sha256.Sum256(rawToken)
	result, err := s.groupStore.JoinByInvite(ctx, currentUserID, hash[:])
	if err != nil {
		return nil, fmt.Errorf("join group by invite: %w", err)
	}

	if len(result.UserIDs) > 0 {
		s.subscriptions.Notify(result.Group.ID)
		s.subscriptions.NotifyLists(result.UserIDs)
	}

	return result.Group, nil
}

func (s *ConversationService) ListPendingGroupInvitations(ctx context.Context, currentUserID int64) ([]conversation.GroupInvitation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if currentUserID <= 0 {
		return nil, user.ErrNotFound
	}

	invitations, err := s.repository.ListPendingGroupInvitations(ctx, currentUserID)
	if err != nil {
		return nil, fmt.Errorf("list pending group invitations: %w", err)
	}

	return invitations, nil
}

func (s *ConversationService) RespondToInvitation(ctx context.Context, conversationID, currentUserID int64, response conversation.InvitationStatus) error {
	memberIDs, err := s.groupStore.RespondToInvitation(ctx, conversationID, currentUserID, response)
	if err != nil {
		return fmt.Errorf("respond to group invitation: %w", err)
	}

	if len(memberIDs) > 0 {
		s.subscriptions.Notify(conversationID)
		s.subscriptions.NotifyLists(memberIDs)
	}

	return nil
}
