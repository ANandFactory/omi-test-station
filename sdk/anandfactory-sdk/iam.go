package anandfactory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"
)

type Person struct {
	ID          string    `json:"id"`
	OrgID       string    `json:"org_id"`
	Email       string    `json:"email"`
	Name        string    `json:"name"`
	Verified    bool      `json:"verified"`
	DeviceLabel string    `json:"device_label"`
	IsOrgAdmin  bool      `json:"is_org_admin"`
	CreatedAt   time.Time `json:"created_at"`
}

type PersonDetail struct {
	Person   *Person         `json:"person"`
	Bindings []AccessBinding `json:"bindings"`
}

type AccessBinding struct {
	ID            int64     `json:"id"`
	AccessTokenID string    `json:"access_token_id"`
	RoleID        string    `json:"role_id"`
	ResourceType  string    `json:"resource_type"`
	ResourceID    string    `json:"resource_id"`
	Source        string    `json:"source"`
	CreatedAt     time.Time `json:"created_at"`
}

type InviteLinkBinding struct {
	RoleID       string `json:"role_id"`
	ResourceType string `json:"resource_type"`
	ResourceID   string `json:"resource_id"`
}

type InviteLink struct {
	ID        string              `json:"id"`
	OrgID     string              `json:"org_id"`
	Name      string              `json:"name"`
	Bindings  []InviteLinkBinding `json:"bindings"`
	MaxUses   int                 `json:"max_uses"`
	UseCount  int                 `json:"use_count"`
	ExpiresAt *time.Time          `json:"expires_at,omitempty"`
	CreatedBy string              `json:"created_by"`
	CreatedAt time.Time           `json:"created_at"`
}

type InviteLinkResult struct {
	Link      InviteLink `json:"link"`
	InviteURL string     `json:"invite_url"`
	RawToken  string     `json:"raw_token"`
}

type AccessAuditEntry struct {
	ID             int64           `json:"id"`
	Timestamp      time.Time       `json:"timestamp"`
	ActorID        string          `json:"actor_id"`
	ActorName      string          `json:"actor_name"`
	Action         string          `json:"action"`
	TargetMemberID string          `json:"target_member_id"`
	ResourceType   string          `json:"resource_type"`
	ResourceID     string          `json:"resource_id"`
	OldRoleID      string          `json:"old_role_id"`
	NewRoleID      string          `json:"new_role_id"`
	Source         string          `json:"source"`
	Details        json.RawMessage `json:"details,omitempty"`
}

type SystemCapabilities struct {
	Capabilities []string `json:"capabilities"`
	SystemRoles  []Role   `json:"system_roles"`
}

// --- People ---

func (c *Client) ListPeople(ctx context.Context, opts *ListOptions) ([]Person, error) {
	data, err := c.get(ctx, appendListQuery("/people", opts))
	if err != nil {
		return nil, err
	}
	var out []Person
	return out, json.Unmarshal(data, &out)
}

func (c *Client) GetPerson(ctx context.Context, id string) (*PersonDetail, error) {
	data, err := c.get(ctx, "/people/"+id)
	if err != nil {
		return nil, err
	}
	var out PersonDetail
	return &out, json.Unmarshal(data, &out)
}

func (c *Client) UpdatePerson(ctx context.Context, id string, updates map[string]any) (*Person, error) {
	data, err := c.patch(ctx, "/people/"+id, updates)
	if err != nil {
		return nil, err
	}
	var out Person
	return &out, json.Unmarshal(data, &out)
}

func (c *Client) RevokePerson(ctx context.Context, id string) error {
	return c.del(ctx, "/people/"+id)
}

// --- Access bindings ---

func (c *Client) ListPersonBindings(ctx context.Context, personID string, opts *ListOptions) ([]AccessBinding, error) {
	data, err := c.get(ctx, appendListQuery("/people/"+personID+"/bindings", opts))
	if err != nil {
		return nil, err
	}
	var out []AccessBinding
	return out, json.Unmarshal(data, &out)
}

func (c *Client) CreatePersonBinding(ctx context.Context, personID, roleID, resourceType, resourceID string) (*AccessBinding, error) {
	data, err := c.post(ctx, "/people/"+personID+"/bindings", map[string]string{
		"role_id":       roleID,
		"resource_type": resourceType,
		"resource_id":   resourceID,
	})
	if err != nil {
		return nil, err
	}
	var out AccessBinding
	return &out, json.Unmarshal(data, &out)
}

func (c *Client) RemovePersonBinding(ctx context.Context, personID, resourceType, resourceID string) error {
	body, _ := json.Marshal(map[string]string{
		"resource_type": resourceType,
		"resource_id":   resourceID,
	})
	_, err := c.do(ctx, "DELETE", "/people/"+personID+"/bindings", bytes.NewReader(body), "application/json")
	return err
}

func (c *Client) ListResourceBindings(ctx context.Context, resourceType, resourceID string, opts *ListOptions) ([]AccessBinding, error) {
	path := fmt.Sprintf("/resource-bindings?resource_type=%s&resource_id=%s", resourceType, resourceID)
	data, err := c.get(ctx, appendListQuery(path, opts))
	if err != nil {
		return nil, err
	}
	var out []AccessBinding
	return out, json.Unmarshal(data, &out)
}

// --- Invite links ---

func (c *Client) ListInviteLinks(ctx context.Context, opts *ListOptions) ([]InviteLink, error) {
	data, err := c.get(ctx, appendListQuery("/invite-links", opts))
	if err != nil {
		return nil, err
	}
	var out []InviteLink
	return out, json.Unmarshal(data, &out)
}

func (c *Client) CreateInviteLink(ctx context.Context, name string, bindings []InviteLinkBinding, maxUses, ttlHours int) (*InviteLinkResult, error) {
	data, err := c.post(ctx, "/invite-links", map[string]any{
		"name":      name,
		"bindings":  bindings,
		"max_uses":  maxUses,
		"ttl_hours": ttlHours,
	})
	if err != nil {
		return nil, err
	}
	var out InviteLinkResult
	return &out, json.Unmarshal(data, &out)
}

func (c *Client) DeleteInviteLink(ctx context.Context, id string) error {
	return c.del(ctx, "/invite-links/"+id)
}

// --- Access audit ---

func (c *Client) ListAccessAudit(ctx context.Context, filters map[string]string, opts *ListOptions) ([]AccessAuditEntry, error) {
	limit := 100
	if opts != nil && opts.Limit > 0 {
		limit = opts.Limit
	}
	q := fmt.Sprintf("/access-audit?limit=%d", limit)
	if opts != nil && opts.Offset > 0 {
		q += fmt.Sprintf("&offset=%d", opts.Offset)
	}
	for k, v := range filters {
		if v != "" {
			q += "&" + k + "=" + v
		}
	}
	data, err := c.get(ctx, q)
	if err != nil {
		return nil, err
	}
	var out []AccessAuditEntry
	return out, json.Unmarshal(data, &out)
}

// --- Audit logs ---

type AuditLogFilters struct {
	Action string
	Actor  string
	Since  string
	Limit  int
}

type AuditLog struct {
	ID        int64            `json:"id"`
	Timestamp time.Time        `json:"timestamp"`
	Action    string           `json:"action"`
	ActorID   string           `json:"actor_id"`
	ActorName string           `json:"actor_name"`
	IP        string           `json:"ip"`
	RequestID string           `json:"request_id"`
	Details   json.RawMessage  `json:"details"`
}

func (c *Client) ListAuditLogs(ctx context.Context, filters *AuditLogFilters, opts *ListOptions) ([]AuditLog, error) {
	path := "/audit-logs"
	sep := "?"
	if filters != nil {
		if filters.Action != "" {
			path += sep + "action=" + filters.Action
			sep = "&"
		}
		if filters.Actor != "" {
			path += sep + "actor=" + filters.Actor
			sep = "&"
		}
		if filters.Since != "" {
			path += sep + "since=" + filters.Since
			sep = "&"
		}
		if filters.Limit > 0 {
			path += sep + fmt.Sprintf("limit=%d", filters.Limit)
			sep = "&"
		}
	}
	if opts != nil {
		if opts.Limit > 0 && (filters == nil || filters.Limit == 0) {
			path += sep + fmt.Sprintf("limit=%d", opts.Limit)
		}
	}
	data, err := c.get(ctx, path)
	if err != nil {
		return nil, err
	}
	var out []AuditLog
	return out, json.Unmarshal(data, &out)
}

// --- System capabilities ---

func (c *Client) GetSystemCapabilities(ctx context.Context) (*SystemCapabilities, error) {
	data, err := c.get(ctx, "/system-capabilities")
	if err != nil {
		return nil, err
	}
	var out SystemCapabilities
	return &out, json.Unmarshal(data, &out)
}
