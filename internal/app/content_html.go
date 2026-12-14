package app

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"

	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/importer"
)

// contentConvertHTMLCommand runs the Admin API's HTML fragment conversion
// offline. It opens no database, so it cannot check that a mapped media
// version exists; the draft save does.
func contentConvertHTMLCommand(output io.Writer) *cli.Command {
	return &cli.Command{Name: "convert-html", Usage: "Convert an HTML fragment into a native block document without saving it",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "input", Required: true, Usage: "JSON file with the fragment in html and optional image mappings in images"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.NArg() != 0 {
				return errors.New("convert-html takes only named flags")
			}
			raw, err := readBoundedTextFile(c.String("input"), importer.MaxHTMLFragmentRequestBytes)
			if err != nil {
				return errors.New("could not read the bounded HTML conversion request file")
			}
			var in importer.HTMLFragmentRequest
			if err := jsonv2.Unmarshal([]byte(raw), &in, jsonv2.RejectUnknownMembers(true)); err != nil {
				return errors.New("the HTML conversion request must be one JSON object with html and optional images")
			}
			conversion, err := importer.ConvertHTMLFragment(in.HTML, in.Images)
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(conversion)
		},
	}
}
