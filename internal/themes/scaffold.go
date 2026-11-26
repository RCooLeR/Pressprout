package themes

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ScaffoldVersion is the first release version for a new author package.
const ScaffoldVersion = "1.0.0"

// Scaffold creates an editable standalone package from the bundled starter.
func Scaffold(source fs.FS, id, output string) error {
	if !validIdentity(id, ScaffoldVersion) {
		return fmt.Errorf("invalid theme ID %q: use a portable theme ID", id)
	}
	if output == "" {
		return errors.New("theme scaffold output directory is required")
	}
	data, err := fs.ReadFile(source, "theme.json")
	if err != nil {
		return fmt.Errorf("read starter manifest: %w", err)
	}
	var starter map[string]json.RawMessage
	if err := json.Unmarshal(data, &starter); err != nil {
		return fmt.Errorf("read starter manifest: %w", err)
	}
	var starterID string
	if err := json.Unmarshal(starter["id"], &starterID); err != nil {
		return fmt.Errorf("read starter theme ID: %w", err)
	}
	if id == starterID {
		return fmt.Errorf("theme ID %q is reserved for the bundled starter", id)
	}
	starter["id"] = json.RawMessage(fmt.Sprintf("%q", id))
	starter["version"] = json.RawMessage(fmt.Sprintf("%q", ScaffoldVersion))
	data, err = json.MarshalIndent(starter, "", "  ")
	if err != nil {
		return fmt.Errorf("write scaffold manifest: %w", err)
	}
	return writeScaffold(source, output, append(data, '\n'))
}

func writeScaffold(source fs.FS, output string, manifestData []byte) (err error) {
	parent, err := os.OpenRoot(filepath.Dir(output))
	if err != nil {
		return fmt.Errorf("open scaffold output parent directory: %w", err)
	}
	defer parent.Close()
	name := filepath.Base(output)
	if err := parent.Mkdir(name, 0o755); err != nil {
		return fmt.Errorf("create scaffold output directory: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, parent.Remove(name))
		}
	}()
	root, err := parent.OpenRoot(name)
	if err != nil {
		return err
	}
	defer root.Close()
	var created []string
	defer func() {
		if err != nil {
			for i := len(created) - 1; i >= 0; i-- {
				err = errors.Join(err, root.Remove(created[i]))
			}
		}
	}()
	return fs.WalkDir(source, ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || path == "." {
			return walkErr
		}
		name := filepath.FromSlash(path)
		if entry.IsDir() {
			if err := root.Mkdir(name, 0o755); err != nil {
				return err
			}
			created = append(created, name)
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unsupported starter entry %q", path)
		}
		data := manifestData
		if path != "theme.json" {
			var err error
			data, err = fs.ReadFile(source, path)
			if err != nil {
				return err
			}
		}
		file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		created = append(created, name)
		_, err = file.Write(data)
		return errors.Join(err, file.Close())
	})
}
