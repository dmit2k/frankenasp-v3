package asp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const factoryTransformPath = "assets/factory-config-transform.json"
const factoryTransformDestination = "lib/rootfs/factory/factory-config-transform.json"
const factoryTransformSchema = "ASP1-FACTORY-ENABLE-BOOLEAN-V1"

type factoryBooleanTransform struct {
	Schema       string   `json:"schema"`
	Path         string   `json:"path"`
	Selector     []string `json:"selector"`
	BeforeSHA256 string   `json:"before_sha256"`
	AfterSHA256  string   `json:"after_sha256"`
}

// PrepareFactoryDeployment returns the expected deployment bytes from a
// verified cache snapshot: all of it, or for a capture runtime the files it
// declares. The snapshot and its inventory stay untouched.
func PrepareFactoryDeployment(plan AssetPlan, items map[string][]byte, mode string) (map[string][]byte, error) {
	if plan.Runtime.IsCapture() {
		return captureFactoryFiles(plan.Runtime.CaptureFiles, items)
	}
	recipe, ok := plan.Files[factoryTransformPath]
	if !ok {
		return items, nil
	}
	for _, asset := range plan.Installed {
		if asset.Path == factoryTransformPath && asset.Role == "data" && asset.InstallTo == factoryTransformDestination &&
			plan.Schema == ReleaseSchemaV4 && mode == "bundled" {
			return applyFactoryBooleanTransform(recipe, items)
		}
	}
	return nil, errors.New("factory config transform requires its canonical V4 data asset and bundled vendor")
}

func applyFactoryBooleanTransform(recipe []byte, items map[string][]byte) (map[string][]byte, error) {
	var rule factoryBooleanTransform
	if err := strictJSON(recipe, &rule); err != nil {
		return nil, fmt.Errorf("factory config transform: %w", err)
	}
	if rule.Schema != factoryTransformSchema || !SafePath(rule.Path) ||
		!strings.HasPrefix(rule.Path, "vendor/etc/audio-algorithms/") ||
		len(rule.Selector) == 0 || len(rule.Selector) > 8 {
		return nil, errors.New("invalid factory config transform")
	}
	raw := items[rule.Path]
	if len(raw) == 0 || len(raw) > maxReleaseManifest || hashText(raw) != rule.BeforeSHA256 {
		return nil, fmt.Errorf("unrecognized original factory config %s", rule.Path)
	}
	if err := verifyUniqueJSON(raw); err != nil {
		return nil, fmt.Errorf("invalid original factory config %s: %w", rule.Path, err)
	}
	start, value, err := factoryJSONValue(raw, rule.Selector)
	if err != nil {
		return nil, fmt.Errorf("locate factory boolean in %s: %w", rule.Path, err)
	}
	if string(value) != "false" {
		return nil, fmt.Errorf("factory boolean in %s is not false", rule.Path)
	}
	out := make([]byte, 0, len(raw)-1)
	out = append(out, raw[:start]...)
	out = append(out, "true"...)
	out = append(out, raw[start+len(value):]...)
	if hashText(out) != rule.AfterSHA256 {
		return nil, fmt.Errorf("unexpected deployment factory config %s", rule.Path)
	}
	prepared := make(map[string][]byte, len(items))
	for name, content := range items {
		prepared[name] = content
	}
	prepared[rule.Path] = out
	return prepared, nil
}

// factoryJSONValue follows object keys in validated, duplicate-free JSON and
// returns the original byte span of the selected value.
func factoryJSONValue(raw []byte, keys []string) (int, json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return 0, nil, fmt.Errorf("expected an object containing %q", keys[0])
	}
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return 0, nil, err
		}
		var value json.RawMessage
		if err = d.Decode(&value); err != nil {
			return 0, nil, err
		}
		if token != keys[0] {
			continue
		}
		start := int(d.InputOffset()) - len(value)
		if len(keys) == 1 {
			return start, value, nil
		}
		offset, nested, err := factoryJSONValue(value, keys[1:])
		return start + offset, nested, err
	}
	return 0, nil, fmt.Errorf("missing key %q", keys[0])
}
