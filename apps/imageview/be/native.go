package imageview

import (
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
	"os"
	"path/filepath"
)

func registerNative(b *sdk.Bus, launchOpen *string) {
	sdk.HandleNativeLocation(b, func(req wire.NativeLocation) error {
		abs, err := ivFS.Confine(req.Path)
		if err != nil {
			return err
		}
		if _, err = os.Stat(abs); err != nil {
			return err
		}
		*launchOpen = abs
		dir, images := scanImages(filepath.Dir(abs))
		if err := b.Emit("scan_ok", map[string]any{"dir": dir, "images": images, "open": abs}); err != nil {
			return err
		}
		return b.Conn().Raise()
	})
}
