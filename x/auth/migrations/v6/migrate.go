package v6

import (
	"context"

	"cosmossdk.io/collections"

	"github.com/cosmos/cosmos-sdk/x/auth/types"
)

// Migrate from v5 to v6. It sets the new SigVerifyCostMlDsa65 param to its default.
func Migrate(ctx context.Context, params collections.Item[types.Params]) error {
	p, err := params.Get(ctx)
	if err != nil {
		return err
	}

	p.SigVerifyCostMlDsa65 = types.DefaultSigVerifyCostMlDsa65
	if err := p.Validate(); err != nil {
		return err
	}

	return params.Set(ctx, p)
}
