package main

import (
	"testing"

	"github.com/bwmarrin/discordgo"
)

func TestDiscordNames(t *testing.T) {
	b := &discordBridge{webhookID: "id", webhookToken: "token", chatChannel: "chan"}
	for _, c := range []struct {
		name, text, display, avatar string
		event, ok                   bool
	}{
		{"esora", "hi", "esora", "https://mc-heads.net/avatar/esora/64", false, true},
		{"esora (web)", "hi from the bot page", "esora (web)", "https://mc-heads.net/avatar/esora/64", false, true},
		{"~esora", "~esora was killed by a Zombie", "", "https://mc-heads.net/avatar/esora/64", true, true},
		{"~esora", "esora's bot clocked in", "", "https://mc-heads.net/avatar/esora/64", true, true},
		{"bad name (web)", "x", "", "", false, false},
		{"~", "x", "", "", true, false},
		{"evil<script>", "x", "", "", false, false},
	} {
		req, ok := b.chatReq(discordMsg{name: c.name, text: c.text, event: c.event})
		if ok != c.ok {
			t.Errorf("%q: relayed=%v, want %v", c.name, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		switch p := req.payload.(type) {
		case *discordgo.WebhookParams:
			if p.Username != c.display || p.AvatarURL != c.avatar || p.Content != c.text {
				t.Errorf("%q: posted as %q with %q: %q", c.name, p.Username, p.AvatarURL, p.Content)
			}
		case *discordgo.MessageSend: // events: an embed with the text, and the owner's head
			if a := p.Embeds[0].Author; a.Name != c.text || a.IconURL != c.avatar {
				t.Errorf("%q: event %q with %q", c.name, a.Name, a.IconURL)
			}
		default:
			t.Errorf("%q: unexpected payload %T", c.name, p)
		}
	}
}
