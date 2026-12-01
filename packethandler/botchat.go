package packethandler

// Chat on the bot page: what's said in game (and joins, leaves, deaths, Discord), and saying something back from
// the browser. A web message goes through the same spam limits and mutes as in game, under the owner's name and
// the browser's address, and shows as "[web] <name> ..." so everyone knows where it came from.

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
	"unicode"

	"github.com/leNicDev/retromc/level"
	"github.com/leNicDev/retromc/packet/packets"
	"github.com/leNicDev/retromc/player"
)

type ChatLine struct {
	Id    int64  `json:"id"`
	Time  int64  `json:"time"`
	Name  string `json:"name"`
	Msg   string `json:"msg"`
	Event bool   `json:"event,omitempty"` // a join, a leave, a death...
}

const botChatKeep = 60
const botChatMax = 100 // characters a web message may have

// HearChat keeps what's said (a world chat listener; on the game loop)
func (m *BotManager) HearChat(name, msg string, event bool) {
	m.chatSeq++
	m.chat = append(m.chat, ChatLine{Id: m.chatSeq, Time: time.Now().Unix(), Name: stripColours(name), Msg: stripColours(msg), Event: event})
	if len(m.chat) > botChatKeep {
		m.chat = m.chat[len(m.chat)-botChatKeep:]
	}
}

// stripColours removes the game's "§x" colour codes
func stripColours(s string) string {
	var b strings.Builder
	skip := false
	for _, r := range s {
		switch {
		case skip:
			skip = false
		case r == '§':
			skip = true
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// webConn stands in for the browser where the chat checks look at a player's connection (its address, and
// where they'd send "you're sending messages too fast", which the page gets as the error instead)
type webConn struct {
	botConn
	ip net.IP
}

func (c webConn) RemoteAddr() net.Addr { return &net.TCPAddr{IP: c.ip} }

// Say sends a chat message from the bot page
func (m *BotManager) Say(w *level.World, b *Bot, msg, ip string) (string, error) {
	msg = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, stripColours(msg))) // no colour codes (the whole "§x"), no control characters
	if msg == "" {
		return "", errors.New("say something")
	}
	if strings.HasPrefix(msg, "/") {
		return "", errors.New("commands only work in game")
	}
	if r := []rune(msg); len(r) > botChatMax {
		msg = string(r[:botChatMax])
	}
	if w.IsBanned(b.Owner, ip) {
		return "", errors.New("you're banned")
	}
	// the same limits and mutes as in game: the checks see the owner's name and the browser's address
	as := player.NewPlayer(webConn{ip: net.ParseIP(ip)})
	as.Username = b.Owner
	now := time.Now()
	if left := muteRemaining(as, now); left > 0 {
		return "", fmt.Errorf("you're muted for %s", left.Round(time.Second))
	}
	if !allowChat(as, w) {
		if left := muteRemaining(as, now); left > 0 {
			return "", fmt.Errorf("you've been muted for %s for spamming", left.Round(time.Second))
		}
		return "", errors.New("you're sending messages too fast")
	}
	line := packets.ChatMessagePacket{Message: "§7[web]§f <" + b.Owner + "> " + msg}
	w.BroadcastPacket(line.Serialize())
	w.RelayChat(b.Owner+" (web)", msg)
	return "Sent", nil
}

// online: the people in game (not bots)
func online(w *level.World) []string {
	names := []string{}
	w.ForEachPlayer(func(pl *player.Player) {
		if !pl.IsBot && !pl.AuthPending {
			names = append(names, pl.Username)
		}
	})
	return names
}
