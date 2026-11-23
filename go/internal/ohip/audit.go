package ohip

import "context"

// AuditTag is what the audit copy of a write keeps (phase 33b): the operation, the body as the
// tool built it and the record the path names. It rides on the request's context, so the
// recorder hands it on without ever reading the body on the wire (which holds provider tokens
// and, with postCardNumbers, card numbers).
type AuditTag struct {
	Op      string
	Body    []byte
	CloudID string // the record the path names ("" for a create: the Location header gives it)
}

type auditBodyKey struct{}

// WithAuditBody names the body to keep for the writes made with ctx. A caller whose sent body
// differs from the built one sets it: the reservation create and update keep their card
// placeholders, while the body sent holds the tokens (withTokens).
func WithAuditBody(ctx context.Context, raw []byte) context.Context {
	return context.WithValue(ctx, auditBodyKey{}, raw)
}

type auditTagKey struct{}

// tagged marks a write for the audit copy. Every write wrapper calls it (TestEveryWriteHasAuditBody):
// the wrapper's body argument is the body as built, unless the caller named another one.
func tagged(ctx context.Context, op string, body []byte, cloudID string) context.Context {
	if raw, ok := ctx.Value(auditBodyKey{}).([]byte); ok {
		body = raw
	}
	return context.WithValue(ctx, auditTagKey{}, &AuditTag{Op: op, Body: body, CloudID: cloudID})
}

// auditTagOf is the tag of a write, nil when its wrapper did not tag it.
func auditTagOf(ctx context.Context) *AuditTag {
	t, _ := ctx.Value(auditTagKey{}).(*AuditTag)
	return t
}
