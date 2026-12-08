package themes

import (
	"io/fs"

	bundledthemes "github.com/RCooLeR/Pressprout/themes"
)

// InstallStarter installs the starter release included with this executable.
func (r *Repository) InstallStarter() (Release, error) {
	files, err := starterPackage()
	if err != nil {
		return Release{}, err
	}
	return r.installPackage(files)
}

func starterPackage() (map[string][]byte, error) {
	starter := bundledthemes.Starter()
	return collectPackage(func(dirName string, limit int) ([]fs.DirEntry, error) {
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
}
