package auth

import "errors"

type Kind string

const (
	KindUser    Kind = "user"
	KindService Kind = "service"
	KindDev     Kind = "dev"
)

type Principal struct {
	Kind    Kind
	Issuer  string
	Subject string
	Email   string
	// Name is what the provider calls them, as it wrote it; empty when it gave
	// none. What an account may be called by is names.AccountName's to say.
	Name string
}

var ErrUnauthenticated = errors.New("unauthenticated")
