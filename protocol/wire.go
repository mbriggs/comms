package protocol

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

const (
	PeerProtocolVersion = 1
	MessageVersion      = 1
	CrossSessionTag     = "cross-session-message"
)

// AuthFrame is the optional (Unix) / required (Windows) first NDJSON line on a UDS connection.
type AuthFrame struct {
	Type  string `json:"type"`
	Token string `json:"token"`
}

// MessageContent is the nested message payload inside a Claude Code "user" wire frame.
type MessageContent struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// UserFrame is Claude Code's peerProtocol:1 user message wire frame.
type UserFrame struct {
	MsgV     int            `json:"msgV"`
	MsgID    string         `json:"msg_id"`
	Type     string         `json:"type"`
	Message  MessageContent `json:"message"`
	Priority string         `json:"priority,omitempty"`
	From     string         `json:"from,omitempty"`
}

// ControlFrame is Claude Code's peerProtocol:1 control wire frame (e.g. peer_idle_notice, notify_when_idle).
type ControlFrame struct {
	MsgV      int    `json:"msgV"`
	MsgID     string `json:"msg_id"`
	Type      string `json:"type"`
	Action    string `json:"action"`
	From      string `json:"from,omitempty"`
	OrigMsgID string `json:"orig_msg_id,omitempty"`
	Status    string `json:"status,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// RawFrame is used for initial type dispatch when decoding an incoming NDJSON line.
type RawFrame struct {
	Type   string `json:"type"`
	Token  string `json:"token,omitempty"`
	Action string `json:"action,omitempty"`
}

// CrossSessionMeta holds parsed attributes from a <cross-session-message> envelope.
type CrossSessionMeta struct {
	From        string
	FromSession string
	FromName    string
	FromMode    string
	Body        string
	Wrapped     bool
}

// WrapCrossSessionMessage wraps plain text in Claude Code's <cross-session-message> tag format.
// Valid fromMode values in Claude Code are "prompting" and "bypass" (empty omits the attribute).
func WrapCrossSessionMessage(fromAddr, fromSession, fromName, fromMode, body string) string {
	var attrs []string
	if fromAddr != "" {
		attrs = append(attrs, fmt.Sprintf(`from="%s"`, sanitizeAttr(fromAddr)))
	}
	if fromSession != "" {
		attrs = append(attrs, fmt.Sprintf(`from-session="%s"`, sanitizeAttr(fromSession)))
	}
	if fromName != "" {
		attrs = append(attrs, fmt.Sprintf(`from-name="%s"`, sanitizeAttr(fromName)))
	}
	if fromMode == "prompting" || fromMode == "bypass" {
		attrs = append(attrs, fmt.Sprintf(`from-mode="%s"`, fromMode))
	}
	attrStr := ""
	if len(attrs) > 0 {
		attrStr = " " + strings.Join(attrs, " ")
	}
	safeBody := escapeClosingTag(body)
	return fmt.Sprintf("<%s%s>\n%s\n</%s>", CrossSessionTag, attrStr, safeBody, CrossSessionTag)
}

var (
	crossSessionRe = regexp.MustCompile(`(?s)^<cross-session-message([^>]*)>\n(.*)\n</cross-session-message>$`)
	closingTagRe   = regexp.MustCompile(`(?i)</\s*cross-session-message`)
	attrRe         = regexp.MustCompile(`([a-zA-Z0-9_-]+)="([^"]*)"`)
)

func escapeClosingTag(body string) string {
	return closingTagRe.ReplaceAllStringFunc(body, func(match string) string {
		return "&lt;" + match[1:]
	})
}

// UnwrapCrossSessionMessage extracts metadata and plain body from a <cross-session-message> envelope.
// If the input is not wrapped, it returns Wrapped=false and Body=raw.
func UnwrapCrossSessionMessage(raw string) CrossSessionMeta {
	m := crossSessionRe.FindStringSubmatch(raw)
	if m == nil {
		return CrossSessionMeta{Body: raw}
	}
	meta := CrossSessionMeta{
		Body:    m[2],
		Wrapped: true,
	}
	for _, am := range attrRe.FindAllStringSubmatch(m[1], -1) {
		switch am[1] {
		case "from":
			meta.From = am[2]
		case "from-session":
			meta.FromSession = am[2]
		case "from-name":
			meta.FromName = am[2]
		case "from-mode":
			meta.FromMode = am[2]
		}
	}
	return meta
}

// EncodeAuthLine returns the newline-terminated JSON auth line.
func EncodeAuthLine(token string) ([]byte, error) {
	b, err := json.Marshal(AuthFrame{Type: "auth", Token: token})
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// EncodeLine marshals any wire frame as a single newline-terminated JSON line.
func EncodeLine(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func sanitizeAttr(s string) string {
	r := strings.NewReplacer(`"`, "", `<`, "", `>`, "", "\n", " ", "\r", " ")
	return strings.TrimSpace(r.Replace(s))
}
