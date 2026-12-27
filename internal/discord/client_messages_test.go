package discord

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"respawn/internal/discord/discordtest"
)

// TestClientMessages checks direct message channels and posts: the same channel for the
// same user, allowed_mentions always with an empty parse list, Discord's codes 50007 and
// 10003 as sentinel errors and ordered failures as ErrUnavailable.
func TestClientMessages(t *testing.T) {
	fake := newTestFake(t)
	client := newFakeClient(fake, discordtest.DefaultBotToken)
	ctx := context.Background()

	// 1. Open the direct message channel twice: the same ID, a snowflake
	channelID, err := client.CreateDirectMessageChannel(ctx, testMemberID)
	if err != nil || !IsSnowflake(channelID) {
		t.Fatalf("opening the channel: %q, %v", channelID, err)
	}
	if again, err := client.CreateDirectMessageChannel(ctx, testMemberID); err != nil || again != channelID {
		t.Errorf("opening again: %q, %v, want %q", again, err, channelID)
	}

	// 2. A direct message and a channel post, both without mentions
	if err := client.SendMessage(ctx, channelID, "@everyone hello"); err != nil {
		t.Fatalf("direct message: %v", err)
	}
	if err := client.SendMessage(ctx, testChannelID, "post"); err != nil {
		t.Fatalf("channel post: %v", err)
	}
	sentMessages := fake.SentMessages()
	if len(sentMessages) != 2 || sentMessages[0].RecipientUserID != testMemberID || sentMessages[1].RecipientUserID != "" ||
		sentMessages[0].Content != "@everyone hello" {
		t.Fatalf("sent messages = %+v", sentMessages)
	}
	for _, sentMessage := range sentMessages {
		if !sentMessage.HasAllowedMentions || sentMessage.AllowedMentionsParse == nil || len(sentMessage.AllowedMentionsParse) != 0 {
			t.Errorf("allowed_mentions of %+v: want an empty parse list", sentMessage)
		}
	}

	// 3. Errors: unknown channel, blocked direct messages, a member on no server, failures
	if err := client.SendMessage(ctx, "499999999999999999", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown channel: %v", err)
	}
	fake.BlockDirectMessages(testMemberID)
	if err := client.SendMessage(ctx, channelID, "x"); !errors.Is(err, ErrCannotMessageUser) {
		t.Errorf("blocked direct messages: %v", err)
	}
	strangerChannelID, err := client.CreateDirectMessageChannel(ctx, "699999999999999999")
	if err != nil {
		t.Fatalf("opening a channel to a stranger: %v", err)
	}
	if err := client.SendMessage(ctx, strangerChannelID, "x"); !errors.Is(err, ErrCannotMessageUser) {
		t.Errorf("member on no shared server: %v", err)
	}
	fake.FailNextMessages(1, http.StatusServiceUnavailable)
	if err := client.SendMessage(ctx, testChannelID, "x"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("ordered failure: %v", err)
	}
	if err := client.SendMessage(ctx, testChannelID, "x"); err != nil {
		t.Errorf("after the failure: %v", err)
	}

	// 4. Forgotten channels: the old ID is unknown, opening again gives a new one
	fake.ForgetDirectMessageChannels()
	if err := client.SendMessage(ctx, strangerChannelID, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("forgotten channel: %v", err)
	}
	if reopened, err := client.CreateDirectMessageChannel(ctx, testMemberID); err != nil || reopened == channelID {
		t.Errorf("reopened channel %q, %v: want a new ID", reopened, err)
	}
}
