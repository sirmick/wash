package fm

import (
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
)

func registerNative(b *sdk.Bus) {
	sdk.HandleNativeLocation(b, func(req wire.NativeLocation) error {
		if group != nil && group.View().Group != "" {
			return sdk.Err{Code: "owned", Msg: "Files belongs to a Places group"}
		}
		reply, err := listReplyFor("", req.Path)
		if err != nil {
			return err
		}
		if err := b.Emit("list_ok", reply); err != nil {
			return err
		}
		return b.Conn().Raise()
	})
}
