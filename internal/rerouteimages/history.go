package rerouteimages

import (
	"database/sql"
	"os"
	"path/filepath"
	"time"

	_ "github.com/remocode/reroute/internal/sqlitedb"
)

func historyDB(dir string) (*sql.DB, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "job-history.sqlite3")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	f.Close()
	if err = os.Chmod(path, 0600); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`PRAGMA busy_timeout=500; CREATE TABLE IF NOT EXISTS image_jobs (
job_id TEXT PRIMARY KEY, tool TEXT NOT NULL, started_at INTEGER NOT NULL,
finished_at INTEGER, status TEXT NOT NULL, elapsed_seconds INTEGER NOT NULL,
error_code TEXT, diagnostic_id TEXT, attempts INTEGER NOT NULL DEFAULT 0, initial_error_code TEXT
); CREATE INDEX IF NOT EXISTS image_jobs_started ON image_jobs(started_at);`); err != nil {
		db.Close()
		return nil, err
	}
	rows, err := db.Query("PRAGMA table_info(image_jobs)")
	if err != nil {
		db.Close()
		return nil, err
	}
	columns := map[string]bool{}
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var def any
		if err = rows.Scan(&cid, &name, &typ, &notnull, &def, &pk); err != nil {
			rows.Close()
			db.Close()
			return nil, err
		}
		columns[name] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		db.Close()
		return nil, err
	}
	for _, column := range []struct{ name, sql string }{{"attempts", "ALTER TABLE image_jobs ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0"}, {"initial_error_code", "ALTER TABLE image_jobs ADD COLUMN initial_error_code TEXT"}} {
		if !columns[column.name] {
			if _, err = db.Exec(column.sql); err != nil {
				db.Close()
				return nil, err
			}
		}
	}
	return db, nil
}
func saveHistory(dir string, j *task, result Result) bool {
	db, err := historyDB(dir)
	if err != nil {
		return false
	}
	defer db.Close()
	state := result.Status
	var finished any = time.Now().Unix()
	if state == "running" {
		state = "unfinished"
		finished = nil
	}
	tool := "generate_image"
	if j.edit {
		tool = "edit_image"
	}
	_, err = db.Exec(`INSERT INTO image_jobs(job_id,tool,started_at,finished_at,status,elapsed_seconds,error_code,attempts)
VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(job_id) DO UPDATE SET finished_at=excluded.finished_at,status=excluded.status,
elapsed_seconds=excluded.elapsed_seconds,error_code=excluded.error_code,attempts=excluded.attempts WHERE image_jobs.status='unfinished'`,
		result.JobID, tool, j.started.Unix(), finished, state, int64(result.ElapsedSeconds), result.ErrorCode, result.Attempts)
	return err == nil
}
func historyStats(dir string) map[string]any {
	out := map[string]any{"available": false}
	path := filepath.Join(dir, "job-history.sqlite3")
	if _, err := os.Stat(path); err != nil {
		return out
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		return out
	}
	defer db.Close()
	rows, err := db.Query("SELECT status, COUNT(*) FROM image_jobs WHERE started_at >= ? GROUP BY status", time.Now().Add(-24*time.Hour).Unix())
	if err != nil {
		return out
	}
	defer rows.Close()
	counts := map[string]int64{}
	for rows.Next() {
		var state string
		var count int64
		if rows.Scan(&state, &count) != nil {
			return out
		}
		counts[state] = count
	}
	if rows.Err() != nil {
		return out
	}
	out["available"] = true
	out["counts"] = counts
	out["success_rate"] = nil
	if total := counts["completed"] + counts["failed"]; total > 0 {
		out["success_rate"] = float64(counts["completed"]) / float64(total)
	}
	return out
}
