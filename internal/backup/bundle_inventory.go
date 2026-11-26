package backup

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const maxInventoryLineBytes = 4 << 10

func writeBundleInventory(ctx context.Context, root *os.Root, database bundleFile, privateDir, themesDir string) (bundleFile, error) {
	return writeBundleFile(ctx, root, inventoryFile, func(w io.Writer) error {
		out := bufio.NewWriter(w)
		var shape inventoryShape
		record := func(entry bundleFile) error {
			if err := shape.add(entry); err != nil {
				return err
			}
			data, err := json.Marshal(entry)
			if err != nil {
				return err
			}
			if _, err := out.Write(data); err != nil {
				return err
			}
			return out.WriteByte('\n')
		}
		if err := record(database); err != nil {
			return err
		}
		add := func(source *os.Root, name, archivePath string) error {
			file, info, err := openBundleFile(source, name)
			if err != nil {
				return err
			}
			defer file.Close()
			if !validBundlePathSize(archivePath, info.Size()) {
				return fmt.Errorf("invalid backup source file %q", archivePath)
			}
			entry, err := copyBundleFile(ctx, root, archivePath, file, info.Size())
			if err != nil {
				return err
			}
			if entry.Size != info.Size() {
				return fmt.Errorf("file changed while backing up %q", archivePath)
			}
			return record(entry)
		}
		if err := backupBlobs(ctx, privateDir, add); err != nil {
			return err
		}
		if err := backupThemes(ctx, themesDir, add); err != nil {
			return err
		}
		if err := shape.finish(); err != nil {
			return err
		}
		return out.Flush()
	})
}

// The inventory can be much larger than the header. A bounded scanner verifies
// records and the stream checksum without collecting an in-memory file list.
// Exclusive staged file creation rejects duplicate targets and path collisions.
func readBundleInventory(ctx context.Context, root *os.Root, inventory bundleFile, visit func(bundleFile) error) error {
	file, info, err := openBundleFile(root, inventoryFile)
	if err != nil {
		return err
	}
	defer file.Close()
	if info.Size() != inventory.Size {
		return errors.New("backup inventory size mismatch")
	}
	limited := &io.LimitedReader{R: bundleReader{ctx, file}, N: inventory.Size + 1}
	hash := sha256.New()
	scanner := bufio.NewScanner(io.TeeReader(limited, hash))
	scanner.Buffer(make([]byte, maxInventoryLineBytes), maxInventoryLineBytes)
	var shape inventoryShape
	for scanner.Scan() {
		var entry bundleFile
		if err := json.Unmarshal(scanner.Bytes(), &entry, json.RejectUnknownMembers(true)); err != nil {
			return errors.New("invalid backup inventory JSON")
		}
		if err := shape.add(entry); err != nil {
			return err
		}
		if visit != nil {
			if err := visit(entry); err != nil {
				return fmt.Errorf("stage backup entry %q: %w", entry.Path, err)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if limited.N != 1 || hex.EncodeToString(hash.Sum(nil)) != inventory.SHA256 {
		return errors.New("backup inventory checksum mismatch")
	}
	return shape.finish()
}

// Create emits the dump first, private blobs next, then each theme release
// consecutively. The reader can check bounds for one theme release at a time.
type inventoryShape struct {
	dump             bool
	release          string
	digest, manifest bool
	files            int
	bytes            int64
}

func (s *inventoryShape) add(entry bundleFile) error {
	if !validBundlePathSize(entry.Path, entry.Size) || !validDigest(entry.SHA256) {
		return errors.New("invalid backup inventory file entry")
	}
	if !s.dump {
		if entry.Path != dumpFile {
			return errors.New("backup inventory must start with a database dump")
		}
		s.dump = true
		return nil
	}
	if entry.Path == dumpFile {
		return errors.New("backup inventory repeats the database dump")
	}
	if digest, ok := strings.CutPrefix(entry.Path, PrivateDirectory+"/"); ok {
		if s.release != "" || digest != entry.SHA256 {
			return errors.New("invalid private blob in backup inventory")
		}
		return nil
	}
	parts := strings.SplitN(entry.Path, "/", 4)
	release := strings.Join(parts[:3], "/")
	if s.release != release {
		if err := s.finish(); err != nil {
			return err
		}
		*s = inventoryShape{dump: true, release: release}
	}
	switch parts[3] {
	case "digest":
		if s.digest {
			return errors.New("backup inventory repeats a theme digest")
		}
		s.digest = true
	default:
		s.manifest = s.manifest || parts[3] == "package/theme.json"
		s.files++
		s.bytes += entry.Size
		if s.files > maxThemeEntries || s.bytes > maxThemePackageBytes {
			return errors.New("backup theme package exceeds size limits")
		}
	}
	return nil
}

func (s *inventoryShape) finish() error {
	if !s.dump {
		return errors.New("backup inventory has no database dump")
	}
	if s.release != "" && (!s.digest || !s.manifest) {
		return errors.New("backup theme release has no digest or package manifest")
	}
	return nil
}
