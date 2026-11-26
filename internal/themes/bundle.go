package themes

import (
	"io/fs"

	bundledthemes "pressprout/themes"
)

// InstallStarter installs the starter release included with this executable.
func (r *Repository) InstallStarter() (Release, error) {
	starter := bundledthemes.Starter()
	files, err := collectPackage(func(dirName string, limit int) ([]fs.DirEntry, error) {
		dir, err := starter.Open(dirName)
		if err != nil {
			return nil, err
		}
		defer dir.Close()
		return dir.(fs.ReadDirFile).ReadDir(limit)
	}, func(name string, limit int) ([]byte, error) {
		file, err := starter.Open(name)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		return readContents(file, limit)
	})
	if err != nil {
		return Release{}, err
	}
	return r.installPackage(files)
}
