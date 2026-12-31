package hub

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

// Supported global IM connector platforms.
const (
	IMPlatformFeishu   = "feishu"
	IMPlatformTelegram = "telegram"
)

// Supported ConnectorRouteBinding target kinds.
const (
	ConnectorTargetBot       = "bot"
	ConnectorTargetGroup     = "group"
	ConnectorTargetFactory   = "factory"
	ConnectorTargetWorkspace = "workspace"
)

// ConnectorStatus reports the effective availability of a global IM connector
// or downstream route binding during revocation cascade resolution.
type ConnectorStatus string

const (
	ConnectorStatusActive   ConnectorStatus = "active"
	ConnectorStatusDisabled ConnectorStatus = "disabled"
	ConnectorStatusRevoked  ConnectorStatus = "revoked"
	ConnectorStatusMissing  ConnectorStatus = "missing"
)

// Validation bounds for IMConnector and ConnectorRouteBinding fields.
const (
	MaxConnectorIDLen     = 64
	MaxConnectorNameLen   = 120
	MaxConnectorFieldLen  = 256
	MaxConnectorURLLen    = 512
	MaxConnectorPromptLen = 4096
	MaxConnectorBindings  = 64
	MaxConnectorSenders   = 128
)

// ErrConnectorUnavailable is returned whenever a referenced global IM connector
// is disabled, revoked/deleted, or missing. Callers must fail closed and never
// silently fall back to another connector.
var ErrConnectorUnavailable = errors.New("im connector unavailable")

// ConnectorUnavailableError carries the connector ID and explicit status while
// unwrapping to ErrConnectorUnavailable for errors.Is checks.
type ConnectorUnavailableError struct {
	ConnectorID string
	Status      ConnectorStatus
	Detail      string
}

func (e *ConnectorUnavailableError) Error() string {
	if e == nil {
		return ErrConnectorUnavailable.Error()
	}
	if e.Detail != "" {
		return fmt.Sprintf("%s (%s: %s: %s)", ErrConnectorUnavailable.Error(), e.ConnectorID, e.Status, e.Detail)
	}
	return fmt.Sprintf("%s (%s: %s)", ErrConnectorUnavailable.Error(), e.ConnectorID, e.Status)
}

func (e *ConnectorUnavailableError) Unwrap() error { return ErrConnectorUnavailable }

// ConnectorRouteBinding maps one external IM chat/group on a global connector
// to a specific Hub consumer (bot, group, factory, or workspace) under
// Fail-Closed sender access rules.
type ConnectorRouteBinding struct {
	ID             string   `json:"id"`
	ChatID         string   `json:"chatId"`
	TargetKind     string   `json:"targetKind"` // bot | group | factory | workspace
	TargetID       string   `json:"targetId"`
	Workspace      string   `json:"workspace,omitempty"`
	CustomPrompt   string   `json:"customPrompt,omitempty"`
	OwnerID        string   `json:"ownerId,omitempty"`
	AllowedSenders []string `json:"allowedSenders,omitempty"`
	ReplyOnMention bool     `json:"replyOnMention"`
	DraftOnly      bool     `json:"draftOnly"`
}

// Clone returns a defensive deep copy of the route binding.
func (b ConnectorRouteBinding) Clone() ConnectorRouteBinding {
	cp := b
	if b.AllowedSenders != nil {
		cp.AllowedSenders = slices.Clone(b.AllowedSenders)
	}
	return cp
}

// Normalize trims fields, lowercases TargetKind, and deduplicates AllowedSenders.
func (b ConnectorRouteBinding) Normalize() ConnectorRouteBinding {
	cp := b.Clone()
	cp.ID = strings.TrimSpace(cp.ID)
	cp.ChatID = strings.TrimSpace(cp.ChatID)
	cp.TargetKind = strings.ToLower(strings.TrimSpace(cp.TargetKind))
	cp.TargetID = strings.TrimSpace(cp.TargetID)
	cp.Workspace = strings.TrimSpace(cp.Workspace)
	cp.CustomPrompt = strings.TrimSpace(cp.CustomPrompt)
	cp.OwnerID = strings.TrimSpace(cp.OwnerID)
	if len(cp.AllowedSenders) > 0 {
		seen := make(map[string]struct{}, len(cp.AllowedSenders))
		cleaned := make([]string, 0, len(cp.AllowedSenders))
		for _, s := range cp.AllowedSenders {
			trimmed := strings.TrimSpace(s)
			if trimmed == "" {
				continue
			}
			if _, dup := seen[trimmed]; dup {
				continue
			}
			seen[trimmed] = struct{}{}
			cleaned = append(cleaned, trimmed)
		}
		if len(cleaned) == 0 {
			cp.AllowedSenders = nil
		} else {
			cp.AllowedSenders = cleaned
		}
	}
	return cp
}

// HasSenderAccessRule reports whether the binding satisfies the Fail-Closed
// requirement of having at least one explicit AllowedSender or an OwnerID.
func (b ConnectorRouteBinding) HasSenderAccessRule() bool {
	if strings.TrimSpace(b.OwnerID) != "" {
		return true
	}
	for _, s := range b.AllowedSenders {
		if strings.TrimSpace(s) != "" {
			return true
		}
	}
	return false
}

// Validate checks route binding bounds and target invariants. When failClosed
// is true (e.g., parent connector is enabled), at least one AllowedSender or
// OwnerID is strictly required.
func (b ConnectorRouteBinding) Validate(failClosed bool) error {
	b = b.Normalize()
	if b.ID != "" {
		if err := validateConnectorIdentifier("binding id", b.ID); err != nil {
			return err
		}
	}
	if b.ChatID == "" {
		return errors.New("connector route binding chatId is required")
	}
	if err := validateBoundedText("binding chatId", b.ChatID, MaxConnectorFieldLen); err != nil {
		return err
	}
	switch b.TargetKind {
	case ConnectorTargetBot, ConnectorTargetGroup, ConnectorTargetFactory, ConnectorTargetWorkspace:
	default:
		return fmt.Errorf("unsupported connector target kind %q", b.TargetKind)
	}
	if b.TargetID == "" {
		return errors.New("connector route binding targetId is required")
	}
	if err := validateBoundedText("binding targetId", b.TargetID, MaxConnectorFieldLen); err != nil {
		return err
	}
	if b.Workspace != "" {
		if err := validateBoundedText("binding workspace", b.Workspace, MaxConnectorURLLen); err != nil {
			return err
		}
	}
	if utf8.RuneCountInString(b.CustomPrompt) > MaxConnectorPromptLen {
		return fmt.Errorf("binding customPrompt exceeds %d characters", MaxConnectorPromptLen)
	}
	if strings.ContainsRune(b.CustomPrompt, '\x00') {
		return errors.New("binding customPrompt contains NUL character")
	}
	if b.OwnerID != "" {
		if err := validateBoundedText("binding ownerId", b.OwnerID, MaxConnectorFieldLen); err != nil {
			return err
		}
	}
	if len(b.AllowedSenders) > MaxConnectorSenders {
		return fmt.Errorf("binding allowedSenders exceeds %d entries", MaxConnectorSenders)
	}
	for _, sender := range b.AllowedSenders {
		if err := validateBoundedText("binding allowedSender", sender, MaxConnectorFieldLen); err != nil {
			return err
		}
	}
	if failClosed && !b.HasSenderAccessRule() {
		return fmt.Errorf("enabled connector binding for chat %q requires at least one allowedSender or ownerId (fail-closed)", b.ChatID)
	}
	return nil
}

// IMConnector describes one global external IM platform connector (Feishu or
// Telegram) stored in the Hub resource pool. Raw credentials (bot tokens, app
// secrets, signing secrets) are NEVER serialized to JSON; only opaque SecretRef
// metadata is persisted.
type IMConnector struct {
	ID             string                  `json:"id"`
	Name           string                  `json:"name"`
	Platform       string                  `json:"platform"` // feishu | telegram
	Enabled        bool                    `json:"enabled"`
	Revoked        bool                    `json:"revoked,omitempty"`
	AppID          string                  `json:"appId,omitempty"`
	BotOpenID      string                  `json:"botOpenId,omitempty"`
	BotName        string                  `json:"botName,omitempty"`
	WebhookBaseURL string                  `json:"webhookBaseUrl,omitempty"`
	SecretRef      string                  `json:"secretRef,omitempty"`
	Secret         string                  `json:"-"` // never persisted to JSON
	SigningSecret  string                  `json:"-"` // never persisted to JSON
	Bindings       []ConnectorRouteBinding `json:"bindings,omitempty"`
	CreatedAt      int64                   `json:"createdAt,omitempty"`
	UpdatedAt      int64                   `json:"updatedAt,omitempty"`
}

// Clone returns a defensive deep copy of the connector and its bindings.
func (c IMConnector) Clone() IMConnector {
	cp := c
	if c.Bindings != nil {
		cp.Bindings = make([]ConnectorRouteBinding, len(c.Bindings))
		for i, b := range c.Bindings {
			cp.Bindings[i] = b.Clone()
		}
	}
	return cp
}

// StripSecrets returns a clone with all runtime-only raw secret fields cleared.
func (c IMConnector) StripSecrets() IMConnector {
	cp := c.Clone()
	cp.Secret = ""
	cp.SigningSecret = ""
	return cp
}

// Normalize trims strings, lowercases Platform, and normalizes all bindings.
func (c IMConnector) Normalize() IMConnector {
	cp := c.Clone()
	cp.ID = strings.TrimSpace(cp.ID)
	cp.Name = strings.TrimSpace(cp.Name)
	cp.Platform = strings.ToLower(strings.TrimSpace(cp.Platform))
	cp.AppID = strings.TrimSpace(cp.AppID)
	cp.BotOpenID = strings.TrimSpace(cp.BotOpenID)
	cp.BotName = strings.TrimSpace(cp.BotName)
	cp.WebhookBaseURL = strings.TrimRight(strings.TrimSpace(cp.WebhookBaseURL), "/")
	cp.SecretRef = strings.TrimSpace(cp.SecretRef)
	for i := range cp.Bindings {
		cp.Bindings[i] = cp.Bindings[i].Normalize()
	}
	return cp
}

// Status returns the effective lifecycle status of this connector.
func (c IMConnector) Status() ConnectorStatus {
	if c.Revoked {
		return ConnectorStatusRevoked
	}
	if !c.Enabled {
		return ConnectorStatusDisabled
	}
	return ConnectorStatusActive
}

// Validate enforces strict bounds, platform/target validation, and Fail-Closed
// sender rules for enabled connectors.
func (c IMConnector) Validate() error {
	c = c.Normalize()
	if c.ID != "" {
		if err := validateConnectorIdentifier("connector id", c.ID); err != nil {
			return err
		}
	}
	if c.Name == "" {
		return errors.New("connector name is required")
	}
	if err := validateBoundedText("connector name", c.Name, MaxConnectorNameLen); err != nil {
		return err
	}
	switch c.Platform {
	case IMPlatformFeishu, IMPlatformTelegram:
	default:
		return fmt.Errorf("unsupported connector platform %q", c.Platform)
	}
	if c.Revoked && c.Enabled {
		return errors.New("revoked connector cannot be enabled")
	}
	for _, field := range []struct {
		label, val string
	}{
		{"appId", c.AppID},
		{"botOpenId", c.BotOpenID},
		{"botName", c.BotName},
		{"secretRef", c.SecretRef},
	} {
		if field.val != "" {
			if err := validateBoundedText("connector "+field.label, field.val, MaxConnectorFieldLen); err != nil {
				return err
			}
		}
	}
	if c.WebhookBaseURL != "" {
		if err := validateBoundedText("connector webhookBaseUrl", c.WebhookBaseURL, MaxConnectorURLLen); err != nil {
			return err
		}
		parsed, err := url.Parse(c.WebhookBaseURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return fmt.Errorf("connector webhookBaseUrl %q must be a valid http/https URL", c.WebhookBaseURL)
		}
	}
	if len(c.Bindings) > MaxConnectorBindings {
		return fmt.Errorf("connector bindings exceed %d entries", MaxConnectorBindings)
	}
	seenChats := make(map[string]struct{}, len(c.Bindings))
	seenBindingIDs := make(map[string]struct{}, len(c.Bindings))
	for _, b := range c.Bindings {
		if err := b.Validate(c.Enabled); err != nil {
			return err
		}
		if _, dup := seenChats[b.ChatID]; dup {
			return fmt.Errorf("duplicate route binding for chatId %q", b.ChatID)
		}
		seenChats[b.ChatID] = struct{}{}
		if b.ID != "" {
			if _, dup := seenBindingIDs[b.ID]; dup {
				return fmt.Errorf("duplicate route binding id %q", b.ID)
			}
			seenBindingIDs[b.ID] = struct{}{}
		}
	}
	return nil
}

// ResolvedConnectorBinding reports one binding together with the explicit
// availability status of its owning global connector.
type ResolvedConnectorBinding struct {
	ConnectorID   string                `json:"connectorId"`
	ConnectorName string                `json:"connectorName,omitempty"`
	Platform      string                `json:"platform,omitempty"`
	Status        ConnectorStatus       `json:"status"`
	Binding       ConnectorRouteBinding `json:"binding"`
}

// Clone returns a defensive copy of the resolved binding.
func (r ResolvedConnectorBinding) Clone() ResolvedConnectorBinding {
	cp := r
	cp.Binding = r.Binding.Clone()
	return cp
}

func validateConnectorIdentifier(label, id string) error {
	if utf8.RuneCountInString(id) > MaxConnectorIDLen {
		return fmt.Errorf("%s exceeds %d characters", label, MaxConnectorIDLen)
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return fmt.Errorf("%s %q must use ASCII letters, digits, '-' or '_'", label, id)
		}
	}
	return nil
}

func validateBoundedText(label, value string, maxRunes int) error {
	if utf8.RuneCountInString(value) > maxRunes {
		return fmt.Errorf("%s exceeds %d characters", label, maxRunes)
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%s contains control characters", label)
		}
	}
	return nil
}
