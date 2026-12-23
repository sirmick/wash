package edit

import (
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
	"os"
)

func registerNative(b *sdk.Bus) {
	sdk.HandleNativeLocation(b, func(req wire.NativeLocation) error {
		agentMu.Lock()
		defer agentMu.Unlock()
		if owner != "" || (group != nil && group.View().Group != "") {
			return sdk.Err{Code: "owned", Msg: "editor belongs to an agent"}
		}
		abs, err := editFS.Confine(req.Path)
		if err != nil {
			return err
		}
		info, err := os.Stat(abs)
		if err != nil {
			return sdk.Err{Code: "missing_target", Msg: err.Error()}
		}
		if !info.Mode().IsRegular() {
			return sdk.Err{Code: "unsupported", Msg: "not a regular file"}
		}
		if err := b.Emit("cmd.open_file", editorShowReq{Path: abs, Line: req.Line, Col: req.Col}); err != nil {
			return err
		}
		return b.Conn().Raise()
	})
}
