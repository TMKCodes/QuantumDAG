package app

import (
	"os"
	"path"
	"strconv"
	"unsafe"

	"github.com/pkg/errors"
)

// currentDatabaseVersion has to be raised when this version cannot use the data an older one stored.
//
//   - 2: MaxBlockLevel went from 225 to 242. Parents and GHOSTDAG data are stored per block level, and headers
//     commit to their parents on every level. A node that continued a version 1 chain had nearly all of it at
//     level 0, so it sent the whole chain as its pruning proof, and it mined blocks other nodes refused.
const currentDatabaseVersion = 2

func checkDatabaseVersion(dbPath string) (err error) {
	versionFileName := versionFilePath(dbPath)

	versionBytes, err := os.ReadFile(versionFileName)
	if err != nil {
		if os.IsNotExist(err) { // If version file doesn't exist, we assume that the database is new
			return createDatabaseVersionFile(dbPath, versionFileName)
		}
		return err
	}
	// The file is created before the version is written, so a crash or a full disk in between leaves it empty.
	if len(versionBytes) == 0 {
		return errors.Errorf("Database version file %s is empty. Expected version: %d", versionFileName, currentDatabaseVersion)
	}
	versionBytesStr := unsafe.String(&versionBytes[0], len(versionBytes))
	databaseVersion, err := strconv.Atoi(versionBytesStr)
	if err != nil {
		return err
	}

	if databaseVersion != currentDatabaseVersion {
		return errors.Errorf("The database in %s has version %d and this version of qdag needs version %d. It cannot "+
			"be upgraded: start once with --reset-db to delete it and sync again", dbPath, databaseVersion, currentDatabaseVersion)
	}

	return nil
}

func createDatabaseVersionFile(dbPath string, versionFileName string) error {
	err := os.MkdirAll(dbPath, 0o700)
	if err != nil {
		return err
	}

	versionFile, err := os.Create(versionFileName)
	if err != nil {
		return err
	}
	defer versionFile.Close()

	versionString := strconv.Itoa(currentDatabaseVersion)
	_, err = versionFile.Write([]byte(versionString))
	return err
}

func versionFilePath(dbPath string) string {
	dbVersionFileName := path.Join(dbPath, "version")
	return dbVersionFileName
}
