package entrypoint

import (
	"context"
	"fmt"
	"io"
	"io/fs"

	"github.com/pkg/errors"
	"github.com/wrouesnel/badgeserv/assets"
	"github.com/wrouesnel/badgeserv/pkg/server"
)

// dispatchCommands runs command, the command line parsed into cli.
func dispatchCommands(ctx context.Context, command string, cli *cliConfig, stdOut io.Writer) error {
	var err error

	switch command {
	case "api":
		err = server.API(ctx, cli.API, cli.Badges, cli.Assets, cli.BadgeConfigDir)

	case "debug assets list":
		err = fs.WalkDir(assets.Assets(), ".", func(path string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(stdOut, "%s\n", path)
			return err
		})

	case "debug assets cat <filename>":
		var content []byte
		if content, err = assets.ReadFile(cli.Debug.Assets.Cat.Filename); err == nil {
			_, err = stdOut.Write(content)
		}
	}

	if err != nil {
		return errors.Wrap(err, command)
	}
	return nil
}
