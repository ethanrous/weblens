// Package wlfs provides filesystem abstraction and path manipulation utilities.
package wlfs

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/rs/zerolog/log"
)

var absPathMap = make(map[string]string)
var pathMapLock = sync.RWMutex{}

// RegisterAbsolutePrefix registers an alias for an absolute filesystem path.
func RegisterAbsolutePrefix(alias, path string) error {
	log.Trace().Msgf("Registering absolute path alias: %s -> %s", alias, path)

	if !strings.HasPrefix(path, "/") {
		return wlerrors.Errorf("absolute path must start with /, but got: [%s]", path)
	}

	if _, err := os.Stat(path); os.IsNotExist(err) {
		err = os.MkdirAll(path, os.ModePerm)
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	if !strings.HasSuffix(path, "/") {
		path += "/"
	}

	pathMapLock.Lock()
	defer pathMapLock.Unlock()

	absPathMap[alias] = path

	return nil
}

// ToAbsolute converts the Filepath to an absolute filesystem path. A path that leads out of its root has none, and the result is empty.
func (wf Filepath) ToAbsolute() string {
	if wf.RootAlias == "" {
		return ""
	}

	absPrefix, err := getAbsolutePrefix(wf.RootAlias)
	if err != nil {
		log.Error().Err(err).Msgf("Failed to get absolute prefix for alias: %s", wf.RootAlias)

		return ""
	}

	if !filepath.IsLocal("./" + wf.RelPath) {
		log.Error().Err(ErrInvalidPortablePath).Msgf("Path leads out of its root: %s", wf)

		return ""
	}

	return absPrefix + wf.RelPath
}

func getAbsolutePrefix(alias string) (string, error) {
	pathMapLock.RLock()
	defer pathMapLock.RUnlock()

	root, ok := absPathMap[alias]
	if !ok {
		return "", wlerrors.Errorf("no absolute path registered for alias: %s", alias)
	}

	return root, nil
}
