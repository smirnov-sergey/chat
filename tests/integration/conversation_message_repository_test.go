//go:build integration

package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/repository"

	"github.com/jackc/pgx/v5/pgconn"
)

func assertConversationMessage(t *testing.T, ctx context.Context, db *sql.DB, want conversation.Message) {
	t.Helper()
	var got conversation.Message
	if err := db.QueryRowContext(ctx, `
		SELECT id, conversation_id, sender_user_id, text, created_at, client_message_id::text
		FROM conversations_messages WHERE id = $1`, want.ID).
		Scan(&got.ID, &got.ConversationID, &got.SenderUserID, &got.Text, &got.CreatedAt, &got.ClientMessageID); err != nil {
		t.Fatal(err)
	}
	if got.ID <= 0 || got.ID != want.ID || got.ConversationID != want.ConversationID ||
		got.SenderUserID != want.SenderUserID || got.Text != want.Text || !got.CreatedAt.Equal(want.CreatedAt) ||
		!reflect.DeepEqual(got.ClientMessageID, want.ClientMessageID) {
		t.Fatalf("message = %+v, want %+v", got, want)
	}
}

func TestConversationMessageRepositoryFindByClientMessageID(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Date(2026, 12, 21, 12, 0, 0, 123456000, time.UTC)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], now)
	if err != nil {
		t.Fatal(err)
	}
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], now)
	if err != nil {
		t.Fatal(err)
	}
	repo := repository.NewConversationMessageRepository(db)

	clientID := "0c9346c6-bc87-4a2d-b813-22c4110d3a14"
	unknownClientID := "2a26e6c6-dd87-4a2d-b813-22c4110d3a14"
	messages := []conversation.Message{
		{ConversationID: direct.ID, SenderUserID: ids[0], SenderUsername: "ivan", ClientMessageID: &clientID, Text: "Привет", CreatedAt: now},
		{ConversationID: direct.ID, SenderUserID: ids[1], SenderUsername: "anna", ClientMessageID: &clientID, Text: "Ответ", CreatedAt: now},
		{ConversationID: personal.ID, SenderUserID: ids[0], SenderUsername: "ivan", ClientMessageID: &clientID, Text: "Заметка", CreatedAt: now},
	}
	for i := range messages {
		message := &messages[i]
		if err := repo.Create(ctx, message); err != nil {
			t.Fatal(err)
		}
		if message.ClientMessageID == nil || *message.ClientMessageID != clientID {
			t.Fatalf("created message has unexpected client ID: %+v", message)
		}
		assertConversationMessage(t, ctx, db, *message)
	}
	for _, want := range messages {
		got, err := repo.FindByClientMessageID(ctx, want.ConversationID, want.SenderUserID, clientID)
		if err != nil || got == nil || got.OriginalTextHash != nil || got.ID != want.ID || got.ConversationID != want.ConversationID ||
			got.SenderUserID != want.SenderUserID || got.SenderUsername != want.SenderUsername ||
			got.Kind != conversation.MessageKindSent || got.Text != want.Text || !got.CreatedAt.Equal(want.CreatedAt) ||
			got.ClientMessageID == nil || *got.ClientMessageID != clientID {
			t.Fatalf("find message = (%+v, %v), want %+v and no hash", got, err, want)
		}
	}

	for _, tt := range []struct {
		name           string
		conversationID int64
		senderID       int64
		clientID       string
	}{
		{"unknown client ID", direct.ID, ids[0], unknownClientID},
		{"different sender", direct.ID, ids[2], clientID},
		{"different conversation", personal.ID, ids[1], clientID},
	} {
		t.Run(tt.name, func(t *testing.T) {
			message, err := repo.FindByClientMessageID(ctx, tt.conversationID, tt.senderID, tt.clientID)
			if message != nil || err != nil {
				t.Fatalf("find message = (%+v, %v), want (nil, nil)", message, err)
			}
		})
	}

	t.Run("history", func(t *testing.T) {
		otherClientID := newTestClientMessageID(t)
		other := conversation.Message{ConversationID: direct.ID, SenderUserID: ids[0], Text: "Другое сообщение", CreatedAt: now, ClientMessageID: &otherClientID}
		if err := repo.Create(ctx, &other); err != nil {
			t.Fatal(err)
		}
		for _, tt := range []struct {
			name string
			load func() (*conversation.MessagePage, error)
			want []conversation.Message
		}{
			{"latest", func() (*conversation.MessagePage, error) { return repo.List(ctx, direct.ID, ids[0], nil) }, []conversation.Message{other, messages[1], messages[0]}},
			{"after cursor", func() (*conversation.MessagePage, error) { return repo.ListAfter(ctx, direct.ID, ids[0], 0) }, []conversation.Message{messages[0], messages[1], other}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				page, err := tt.load()
				if err != nil || page == nil || len(page.Messages) != len(tt.want) {
					t.Fatalf("history = (%+v, %v), want %d messages", page, err, len(tt.want))
				}
				for i, message := range page.Messages {
					if message.ID != tt.want[i].ID || !reflect.DeepEqual(message.ClientMessageID, tt.want[i].ClientMessageID) {
						t.Fatalf("history message = %+v, want %+v", message, tt.want[i])
					}
				}
			})
		}
	})

	t.Run("conversation preview", func(t *testing.T) {
		items, err := listRepositoryConversations(ctx, repository.NewConversationRepository(db), ids[0])
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if item.ID == personal.ID {
				if item.LastMessage == nil || item.LastMessage.ClientMessageID == nil || *item.LastMessage.ClientMessageID != clientID {
					t.Fatalf("unexpected last message: %+v", item.LastMessage)
				}
				return
			}
		}
		t.Fatal("personal conversation not found")
	})

	t.Run("canceled context", func(t *testing.T) {
		canceledCtx, stop := context.WithCancel(ctx)
		stop()
		message, err := repo.FindByClientMessageID(canceledCtx, direct.ID, ids[0], clientID)
		if message != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("find message = (%+v, %v), want canceled", message, err)
		}
	})
}

func TestConversationMessageRepositoryListGroupMessageReaders(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Now().UTC()
	ownerID, authorID, memberID := ids[0], ids[1], ids[2]
	group := createGroupWithMembers(t, ctx, db, "Семья", ownerID, ids[1:], now)
	otherGroup := createGroupWithMembers(t, ctx, db, "Друзья", ownerID, ids[1:2], now)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ownerID, authorID, now)
	if err != nil {
		t.Fatal(err)
	}
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, authorID, now)
	if err != nil {
		t.Fatal(err)
	}
	repo := repository.NewConversationMessageRepository(db)
	store := repository.NewConversationMessageStore(db)
	groupStore := repository.NewConversationGroupStore(db)
	send := func(conversationID int64) int64 {
		t.Helper()
		messageResult, err := store.Create(ctx, conversationID, authorID, "message", newTestClientMessageID(t), nil)
		if err != nil {
			t.Fatal(err)
		}
		message := messageResult.Message
		return message.ID
	}
	advance := func(conversationID, readerID, messageID int64) {
		t.Helper()
		if _, err := store.AdvanceReadMarker(ctx, conversationID, readerID, messageID); err != nil {
			t.Fatal(err)
		}
	}
	olderID := send(group.ID)
	messageID := send(group.ID)
	newerID := send(group.ID)
	assertReaders := func(want []conversation.GroupMember) {
		t.Helper()
		got, err := repo.ListGroupMessageReaders(ctx, group.ID, authorID, messageID)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("readers = (%+v, %v), want %+v", got, err, want)
		}
	}
	assertReaders([]conversation.GroupMember{})
	advance(group.ID, authorID, newerID)
	advance(group.ID, ownerID, olderID)
	advance(otherGroup.ID, ownerID, send(otherGroup.ID))
	assertReaders([]conversation.GroupMember{})

	owner := conversation.GroupMember{UserID: ownerID, Username: "ivan"}
	member := conversation.GroupMember{UserID: memberID, Username: "oleg"}
	advance(group.ID, memberID, newerID)
	assertReaders([]conversation.GroupMember{member})
	advance(group.ID, ownerID, messageID)
	assertReaders([]conversation.GroupMember{owner, member})

	systemMessage := conversation.Message{
		ConversationID: group.ID, SenderUserID: authorID, Kind: conversation.MessageKindJoinedByLink,
		Text: "system message", CreatedAt: now,
	}
	if err := repo.Create(ctx, &systemMessage); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name                              string
		conversationID, userID, messageID int64
	}{
		{"another author", group.ID, ownerID, messageID},
		{"another conversation", otherGroup.ID, authorID, messageID},
		{"unknown message", group.ID, authorID, 0},
		{"system message", group.ID, authorID, systemMessage.ID},
		{"direct message", direct.ID, authorID, send(direct.ID)},
		{"personal message", personal.ID, authorID, send(personal.ID)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := repo.ListGroupMessageReaders(ctx, tt.conversationID, tt.userID, tt.messageID)
			if got != nil || !errors.Is(err, conversation.ErrNotFound) {
				t.Fatalf("readers = (%+v, %v), want (nil, not found)", got, err)
			}
		})
	}

	if _, err := groupStore.RemoveMember(ctx, group.ID, ownerID, memberID); err != nil {
		t.Fatal(err)
	}
	assertReaders([]conversation.GroupMember{owner})
	if err := groupStore.CreateInvitations(ctx, group.ID, ownerID, []int64{memberID}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := groupStore.RespondToInvitation(ctx, group.ID, memberID, conversation.InvitationStatusAccepted); err != nil {
		t.Fatal(err)
	}
	assertReaders([]conversation.GroupMember{owner})
	if _, err := groupStore.RemoveMember(ctx, group.ID, authorID, authorID); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.ListGroupMessageReaders(ctx, group.ID, authorID, messageID); got != nil || !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("readers after author left = (%+v, %v), want (nil, not found)", got, err)
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if got, err := repo.ListGroupMessageReaders(canceled, group.ID, authorID, messageID); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("readers = (%+v, %v), want (nil, canceled)", got, err)
	}
}

func TestConversationMessageRepositoryCreate(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Date(2026, 11, 23, 15, 0, 0, 123456789, time.FixedZone("UTC+3", 3*60*60))
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], now)
	if err != nil {
		t.Fatal(err)
	}
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], now)
	if err != nil {
		t.Fatal(err)
	}
	repo := repository.NewConversationMessageRepository(db)
	for _, tt := range []struct {
		name           string
		conversationID int64
		senderUserID   int64
	}{
		{"direct first sender", direct.ID, ids[0]},
		{"direct second sender", direct.ID, ids[1]},
		{"personal", personal.ID, ids[0]},
	} {
		t.Run(tt.name, func(t *testing.T) {
			clientMessageID := newTestClientMessageID(t)
			message := conversation.Message{
				ConversationID:  tt.conversationID,
				SenderUserID:    tt.senderUserID,
				ClientMessageID: &clientMessageID,
				Text:            "  Привет! 👋\nВторая строка\t ",
				CreatedAt:       now,
			}
			if err := repo.Create(ctx, &message); err != nil {
				t.Fatal(err)
			}
			if message.ConversationID != tt.conversationID || message.SenderUserID != tt.senderUserID ||
				message.Text != "  Привет! 👋\nВторая строка\t " || !message.CreatedAt.Equal(now.Truncate(time.Microsecond)) {
				t.Fatalf("unexpected saved message: %+v", message)
			}
			assertConversationMessage(t, ctx, db, message)
		})
	}
}

func TestConversationMessageRepositoryCreateErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Date(2026, 11, 23, 12, 0, 0, 123456789, time.UTC)
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], now)
	if err != nil {
		t.Fatal(err)
	}
	repo := repository.NewConversationMessageRepository(db)
	for _, tt := range []struct {
		name           string
		conversationID int64
		senderUserID   int64
		constraint     string
	}{
		{"unknown conversation", -1, ids[0], "conversations_messages_conversation_id_fkey"},
		{"unknown sender", personal.ID, -1, "conversations_messages_sender_user_id_fkey"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			clientMessageID := newTestClientMessageID(t)
			message := conversation.Message{ID: 42, ConversationID: tt.conversationID, SenderUserID: tt.senderUserID, Text: "text", CreatedAt: now, ClientMessageID: &clientMessageID}
			before := message
			err := repo.Create(ctx, &message)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23503" || pgErr.ConstraintName != tt.constraint {
				t.Fatalf("create error = %v, want foreign key violation %s", err, tt.constraint)
			}
			if !reflect.DeepEqual(message, before) {
				t.Fatal("failed creation must not change the message")
			}
		})
	}
	t.Run("canceled context", func(t *testing.T) {
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()
		clientMessageID := newTestClientMessageID(t)
		message := conversation.Message{ID: 42, ConversationID: personal.ID, SenderUserID: ids[0], Text: "text", CreatedAt: now, ClientMessageID: &clientMessageID}
		before := message
		if err := repo.Create(canceledCtx, &message); !errors.Is(err, context.Canceled) {
			t.Fatalf("create error = %v, want context.Canceled", err)
		}
		if !reflect.DeepEqual(message, before) {
			t.Fatal("canceled creation must not change the message")
		}
	})
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM conversations_messages").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("message count = %d, want 0", count)
	}
}

func TestConversationMessageRepositoryCreateTransaction(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], now)
	if err != nil {
		t.Fatal(err)
	}
	for _, commit := range []bool{false, true} {
		name := "rollback"
		if commit {
			name = "commit"
		}
		t.Run(name, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			repo := repository.NewConversationMessageRepository(tx)
			clientMessageID := newTestClientMessageID(t)
			message := conversation.Message{ConversationID: personal.ID, SenderUserID: ids[0], Text: "text", CreatedAt: now, ClientMessageID: &clientMessageID}
			if err := repo.Create(ctx, &message); err != nil {
				t.Fatal(err)
			}
			if commit {
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}
				assertConversationMessage(t, ctx, db, message)
			} else {
				if err := tx.Rollback(); err != nil {
					t.Fatal(err)
				}
				var count int
				if err := db.QueryRowContext(ctx, "SELECT count(*) FROM conversations_messages WHERE id = $1", message.ID).Scan(&count); err != nil {
					t.Fatal(err)
				}
				if count != 0 {
					t.Fatal("rolled back message must not be stored")
				}
			}
			before := message
			if err := repo.Create(ctx, &message); !errors.Is(err, sql.ErrTxDone) {
				t.Fatalf("create error = %v, want sql.ErrTxDone", err)
			}
			if !reflect.DeepEqual(message, before) {
				t.Fatal("creation in a finished transaction must not change the message")
			}
		})
	}
}
