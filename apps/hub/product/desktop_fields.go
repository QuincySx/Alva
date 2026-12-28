package product

// DesktopFields enumerates private fields needed by the same-build local desktop.
// No storage, owner or executable handles can cross this boundary. These fields
// are deliberately absent from public JSON and the remote sharing projection.
func DesktopFields(value any) []any {
	switch v := value.(type) {
	case *SessionProcess:
		return []any{&v.childPath}
	case *TranscriptChunk:
		return []any{&v.entries}
	case *TraceChunk:
		return []any{&v.entries, &v.anchors, &v.starts, &v.product, &v.inherited}
	case *TraceCursor:
		return []any{&v.product}
	case *traceProductRange:
		return []any{&v.low, &v.high, &v.start}
	case *traceEntry:
		return []any{&v.id, &v.sequence, &v.parent, &v.turn, &v.time, &v.kind, &v.namespace, &v.kindExt, &v.summary, &v.uri, &v.bytes, &v.requestID, &v.runID, &v.callID, &v.status, &v.startedAt, &v.endedAt}
	case *traceAnchor:
		return []any{&v.native, &v.turn, &v.product}
	case *traceStart:
		return []any{&v.turn, &v.product}
	case *TraceStep:
		return []any{&v.previousAudit}
	case *Subagent:
		return []any{&v.activityTarget}
	case *WorkspaceExcerpt:
		return []any{&v.command}
	case *Interaction:
		return []any{&v.path, &v.request, &v.question, &v.handle, &v.labels}
	case *EngineInteractionHandle:
		return []any{&v.session, &v.branch, &v.request, &v.kind, &v.binding}
	}
	return nil
}
