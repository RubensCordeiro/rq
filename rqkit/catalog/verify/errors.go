package verify

type Error struct {
	name string
	text string
}

func (e *Error) Error() string { return e.text }

func (e *Error) Name() string { return e.name }

var (
	ErrSignature      = &Error{"signature", "catalog signature does not match"}
	ErrUnknownKey     = &Error{"unknown_key", "unknown signing key, update rq"}
	ErrTrustedComment = &Error{"trusted_comment", "catalog trusted comment does not match the catalog"}
	ErrCatalog        = &Error{"catalog", "catalog is not valid"}
)
