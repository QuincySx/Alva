// INPUT: Indexed native child link, owner-scoped parent and its actual tool intent/outcome
// OUTPUT: PageChildLinks implementing storage.ChildLinkLister
// POS: [platform / durable storage] Pages actual direct child relationships without scanning messages or adopting execution.
package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

// PageChildLinks reads verified, ascending direct links after the given link sequence.
func (r *Repository) PageChildLinks(ctx context.Context, owner, parent string, after uint64, limit int) ([]storage.ChildLinkEvidence, error) {
	if limit < 1 || limit > 100 {
		return nil, errors.New("child link page limit must be 1..100")
	}
	type linkMeta struct {
		evidence        storage.ChildLinkEvidence
		linkID          string
		artifactID      string
		linkKind        string
		linkNamespace   string
		linkType        string
		linkVersion     uint32
		parentJSON      string
		artifactOwner   string
		artifactKind    string
		artifactBytes   int64
		intentID        string
		intentKind      string
		intentNamespace string
		intentType      string
		intentVersion   uint32
		intentRunID     string
		childExists     bool
		actualParent    string
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, storage.ErrClosed
	}
	if err := authorize(ctx, r.db, owner, parent); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT c.child_id,c.link_seq,c.link_id,COALESCE(i.seq,0),coalesce(i.call_id,''),COALESCE(o.seq,0),
 l.id,l.artifact_id,l.kind,l.namespace,l.type,l.schema_version,coalesce(l.parent_json,''),
 coalesce(a.session_id,''),coalesce(a.kind,''),coalesce(a.bytes,-1),
 coalesce(i.id,''),coalesce(i.kind,''),coalesce(i.namespace,''),coalesce(i.type,''),coalesce(i.schema_version,0),coalesce(i.run_id,''),
 s.id,coalesce(s.parent_id,'')
 FROM child_links c JOIN records l ON l.session_id=c.parent_id AND l.seq=c.link_seq
 LEFT JOIN artifacts a ON a.id=l.artifact_id
 LEFT JOIN records i ON i.session_id=c.parent_id AND i.seq=json_extract(l.parent_json,'$.sequence')
 LEFT JOIN records o ON o.session_id=i.session_id AND o.run_id=i.run_id AND o.call_id=i.call_id AND o.kind='tool_outcome'
 LEFT JOIN sessions s ON s.owner=? AND s.id=c.child_id
 WHERE c.parent_id=? AND c.link_seq>? ORDER BY c.link_seq LIMIT ?`, owner, parent, after, limit)
	if err != nil {
		return nil, err
	}
	var items []linkMeta
	for rows.Next() {
		var m linkMeta
		var childSessionID sql.NullString
		if err = rows.Scan(
			&m.evidence.ChildID, &m.evidence.Link.Sequence, &m.evidence.Link.RecordID,
			&m.evidence.IntentSequence, &m.evidence.CallID, &m.evidence.OutcomeSequence,
			&m.linkID, &m.artifactID, &m.linkKind, &m.linkNamespace, &m.linkType, &m.linkVersion, &m.parentJSON,
			&m.artifactOwner, &m.artifactKind, &m.artifactBytes,
			&m.intentID, &m.intentKind, &m.intentNamespace, &m.intentType, &m.intentVersion, &m.intentRunID,
			&childSessionID, &m.actualParent,
		); err != nil {
			rows.Close()
			return nil, err
		}
		m.childExists = childSessionID.Valid
		items = append(items, m)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	results := make([]storage.ChildLinkEvidence, 0, len(items))
	for _, m := range items {
		if m.linkKind != string(abi.RecordExtension) || m.linkNamespace != "alva.agent" || m.linkType != "child_session_linked" || m.linkVersion != 1 {
			return nil, errors.New("target is not a supported typed child link")
		}
		if m.artifactOwner != parent || m.artifactKind != "typed-record-json" || m.artifactBytes < 0 || m.artifactBytes > 16<<10 {
			return nil, errors.New("child link artifact is outside its owned bounded record authority")
		}
		data, err := r.readFullLocked(ctx, m.artifactID, 16<<10)
		if err != nil {
			return nil, err
		}
		var record abi.SessionRecord
		if err = json.Unmarshal(data, &record); err != nil {
			return nil, err
		}
		if err = record.Validate(); err != nil {
			return nil, err
		}
		if record.ID != m.linkID || record.Sequence != m.evidence.Link.Sequence || record.Kind != abi.RecordExtension || record.Namespace != m.linkNamespace || record.Type != m.linkType || record.SchemaVersion != m.linkVersion || record.Parent == nil {
			return nil, errors.New("child link record/index identity mismatch")
		}
		var indexedParent abi.RecordReference
		if json.Unmarshal([]byte(m.parentJSON), &indexedParent) != nil || indexedParent != *record.Parent || indexedParent.SessionID != parent || indexedParent.Sequence == 0 || indexedParent.Sequence >= m.evidence.Link.Sequence {
			return nil, errors.New("child causal parent index mismatch")
		}
		var payload struct {
			ParentID string `json:"parent_session_id"`
			ChildID  string `json:"child_session_id"`
			RunID    string `json:"parent_run_id"`
			CallID   string `json:"spawn_tool_call_id"`
			ScopeID  string `json:"child_scope_id"`
		}
		if err = json.Unmarshal(record.Payload, &payload); err != nil {
			return nil, err
		}
		if payload.ParentID != parent || !validIdentity(payload.ChildID) || payload.ChildID == parent || !validIdentity(payload.ScopeID) || payload.RunID == "" || payload.CallID == "" {
			return nil, errors.New("invalid typed child-link payload")
		}
		if m.intentID != indexedParent.RecordID || m.intentKind != string(abi.RecordToolIntent) || m.intentNamespace != "alva.kernel" || m.intentType != "tool_intent" || m.intentVersion != 1 || m.intentRunID != payload.RunID || m.evidence.CallID != payload.CallID {
			return nil, errors.New("child link does not match its actual committed parent tool intent")
		}
		if !m.childExists {
			return nil, storage.ErrNotFound
		}
		if m.actualParent != parent {
			return nil, errors.New("child metadata differs from typed direct-parent link")
		}
		if payload.ChildID != m.evidence.ChildID || m.linkID != m.evidence.Link.RecordID {
			return nil, errors.New("child discovery index differs from its committed link")
		}
		m.evidence.ChildLink = storage.ChildLink{
			ParentID: parent,
			ChildID:  payload.ChildID,
			Link:     abi.RecordReference{SessionID: parent, RecordID: m.linkID, Sequence: m.evidence.Link.Sequence},
		}
		results = append(results, m.evidence)
	}
	return results, nil
}
