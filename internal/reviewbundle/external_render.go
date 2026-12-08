package reviewbundle

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

var rendererLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)

type externalInput struct {
	Tool      string `json:"tool"`
	Version   string `json:"version"`
	Arguments string `json:"arguments_file"`
}

type ExternalRenderEvidence struct {
	Environment     string `json:"environment"`
	Tool            string `json:"tool"`
	Version         string `json:"version"`
	ArgumentsSHA256 string `json:"arguments_sha256"`
	OutputSetSHA256 string `json:"output_set_sha256"`
}

func (run *Prepared) recordExternalRender(root *os.Root, role string, input externalInput, outputs []manifest.Input) error {
	if !rendererLabel.MatchString(input.Tool) || !rendererLabel.MatchString(input.Version) {
		return fmt.Errorf("%s externally rendered manifests require a tool and version label", role)
	}
	args, err := run.readInput(root, input.Arguments, role+".rendered.args", maxSettings)
	if err != nil {
		return err
	}
	run.external = append(run.external, ExternalRenderEvidence{
		Environment: role, Tool: input.Tool, Version: input.Version,
		ArgumentsSHA256: digest(args), OutputSetSHA256: manifestSetDigest(outputs),
	})
	return nil
}

func (m Metadata) validateExternalRenders(seen map[string]bool) error {
	environments := map[string]bool{}
	for _, item := range m.ExternalRenders {
		role := item.Environment
		if (role != "before" && role != "after") || environments[role] || m.inputKind(role) != "manifest" ||
			!rendererLabel.MatchString(item.Tool) || !rendererLabel.MatchString(item.Version) {
			return fmt.Errorf("invalid external renderer metadata")
		}
		var argsSHA string
		var outputs []InputDigest
		for _, input := range m.Inputs {
			if input.Role == role+".rendered.args" {
				argsSHA = input.SHA256
			} else if input.Role == role+".manifest" || strings.HasPrefix(input.Role, role+".manifest.") {
				outputs = append(outputs, input)
			}
		}
		if argsSHA == "" || argsSHA != item.ArgumentsSHA256 || inputSetDigest(outputs) != item.OutputSetSHA256 {
			return fmt.Errorf("external renderer evidence does not match review inputs")
		}
		environments[role] = true
	}
	for _, side := range []string{"before", "after"} {
		if seen[side+".rendered.args"] && !environments[side] {
			return fmt.Errorf("external renderer arguments require provenance metadata")
		}
	}
	return nil
}
