package identity

import (
	"context"

	"github.com/cuihairu/croupier/internal/model"
)

// AdminValidator is the minimal credential validation interface required by LocalProvider,
// implemented by *model.AdminModel. Defined as an interface for testing and substitution.
type AdminValidator interface {
	ValidatePassword(ctx context.Context, username, password string) (*model.Admin, error)
}

// LocalProvider is the default local identity provider, using the admins table for bcrypt credential checks.
type LocalProvider struct {
	admins AdminValidator
}

// NewLocalProvider creates an identity provider backed by the local admins table.
func NewLocalProvider(admins AdminValidator) *LocalProvider {
	return &LocalProvider{admins: admins}
}

// Kind implements PasswordProvider.
func (p *LocalProvider) Kind() string { return KindLocal }

// Authenticate implements PasswordProvider: validates local username/password and maps them to Identity.
func (p *LocalProvider) Authenticate(ctx context.Context, username, password string) (*Identity, error) {
	admin, err := p.admins.ValidatePassword(ctx, username, password)
	if err != nil {
		// Uniformly map to ErrInvalidCredentials; never reveal "no such user" vs "wrong password" upstream.
		return nil, ErrInvalidCredentials
	}
	return &Identity{
		Provider: KindLocal,
		Username: admin.Username,
		Nickname: admin.Nickname,
		Email:    admin.Email,
	}, nil
}
