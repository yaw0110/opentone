package store

import (
	"database/sql"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// copyDBFile and verifyDBFile are the copy and integrity steps. Tests replace them.
var (
	copyDBFile   = copyFile
	verifyDBFile = verifyIntegrity
)

// SetRelocateHooksForTest replaces the copy and integrity steps.
// A nil function restores the real one.
func SetRelocateHooksForTest(copyFn func(src, dst string) error, verifyFn func(path string) error) {
	if copyFn == nil {
		copyDBFile = copyFile
	} else {
		copyDBFile = copyFn
	}
	if verifyFn == nil {
		verifyDBFile = verifyIntegrity
	} else {
		verifyDBFile = verifyFn
	}
}

// RelocateDB copies oldPath onto newPath.
// It checkpoints the WAL into the main file, copies that file to opentone.db.tmp,
// runs PRAGMA integrity_check, then renames the temp file onto newPath.
// The old file is kept as opentone.db.migrated-<date> (any leftover -wal/-shm go with it).
// If newPath already exists, nothing is touched. On error the temp file is removed
// and oldPath is left as a usable database.
func RelocateDB(oldPath, newPath string) error {
	if oldPath == "" || newPath == "" || oldPath == newPath {
		return nil
	}
	if _, err := os.Stat(newPath); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if _, err := os.Stat(oldPath); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(filepath.Dir(newPath), 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(newPath), "opentone.db.tmp")
	if err := relocateInto(oldPath, newPath, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func relocateInto(oldPath, newPath, tmp string) error {
	if err := checkpointWAL(oldPath); err != nil {
		return err
	}
	if err := copyDBFile(oldPath, tmp); err != nil {
		return err
	}
	err := verifyDBFile(tmp)
	// Opening the copy to verify it can leave empty -wal/-shm beside it; they belong to the
	// temp name and would just be litter after the rename.
	_ = os.Remove(tmp + "-wal")
	_ = os.Remove(tmp + "-shm")
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, newPath); err != nil {
		return err
	}
	if err := syncDir(filepath.Dir(newPath)); err != nil {
		return err
	}
	// The new database is in place from here on. Failing to rename the old one into a backup
	// must not send this start back to it: the next start would pick the new file again and
	// anything written to the old one in between would be stranded.
	if err := backupOld(oldPath); err != nil {
		log.Printf("db relocate: could not keep %s as a backup: %v", oldPath, err)
	}
	return nil
}

func checkpointWAL(path string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	var busy, logged, checkpointed int
	qerr := db.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logged, &checkpointed)
	cerr := db.Close()
	if qerr != nil {
		return qerr
	}
	if cerr != nil {
		return cerr
	}
	if busy != 0 {
		return fmt.Errorf("wal checkpoint busy")
	}
	_ = logged
	_ = checkpointed
	return nil
}

func verifyIntegrity(path string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	rows, qerr := db.Query(`PRAGMA integrity_check`)
	if qerr != nil {
		_ = db.Close()
		return qerr
	}
	var msgs []string
	var scanErr error
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			scanErr = err
			break
		}
		msgs = append(msgs, m)
	}
	rerr := rows.Err()
	_ = rows.Close()
	cerr := db.Close()
	if scanErr != nil {
		return scanErr
	}
	if rerr != nil {
		return rerr
	}
	if cerr != nil {
		return cerr
	}
	if len(msgs) != 1 || msgs[0] != "ok" {
		return fmt.Errorf("integrity_check: %s", strings.Join(msgs, "; "))
	}
	return nil
}

func backupOld(oldPath string) error {
	backup := backupPath(oldPath)
	if err := os.Rename(oldPath, backup); err != nil {
		return err
	}
	for _, suf := range []string{"-wal", "-shm"} {
		src := oldPath + suf
		if _, err := os.Stat(src); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			log.Printf("db relocate: %s: %v", src, err)
			continue
		}
		if err := os.Rename(src, backup+suf); err != nil {
			// The main file is already the backup. A leftover sidecar is not the database.
			log.Printf("db relocate: leave %s: %v", src, err)
		}
	}
	return nil
}

func backupPath(oldPath string) string {
	day := time.Now().Format("2006-01-02")
	base := oldPath + ".migrated-" + day
	if _, err := os.Stat(base); os.IsNotExist(err) {
		return base
	}
	stamped := oldPath + ".migrated-" + time.Now().Format("2006-01-02-150405")
	if _, err := os.Stat(stamped); os.IsNotExist(err) {
		return stamped
	}
	return oldPath + ".migrated-" + time.Now().Format("2006-01-02-150405.000000000")
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	syncErr := out.Sync()
	closeErr := out.Close()
	if copyErr != nil {
		os.Remove(dst)
		return copyErr
	}
	if syncErr != nil {
		os.Remove(dst)
		return syncErr
	}
	if closeErr != nil {
		os.Remove(dst)
		return closeErr
	}
	return nil
}
