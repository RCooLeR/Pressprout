package app

import "errors"

func validateDevelopmentTheme(directory, source string, watch bool) error {
	if directory != "" && source != "" {
		return errors.New("theme-dir and theme-source are mutually exclusive")
	}
	if watch && directory == "" && source == "" {
		return errors.New("watch-theme requires theme-dir or theme-source")
	}
	return nil
}
