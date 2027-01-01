package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

const packWarningKey = "desktop.pack_warning:"

type packWarningRecord struct {
	Messages []string `json:"messages"`
	Original bool     `json:"original"`
}

func seriesPackWarning(count int) string {
	return fmt.Sprintf("属于 %d 个系列，打包仅采用第一个", count)
}

func packWarningValue(db sqliteReader, gid string) (string, error) {
	var value string
	err := db.QueryRow("SELECT coalesce(nullif(value,''),'{}') FROM config WHERE key=?", packWarningKey+gid).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

func packWarnings(db sqliteReader, gid string) (messages []string, original bool, err error) {
	if !hasConfigColumns(db) {
		return nil, false, nil
	}
	value, err := packWarningValue(db, gid)
	if err != nil || value == "" {
		return nil, false, err
	}
	var record packWarningRecord
	if err := json.Unmarshal([]byte(value), &record); err != nil || len(record.Messages) == 0 {
		// A damaged diagnostic must not prevent opening the book for repair.
		return []string{"打包警告记录无法读取，请重新打包后核对。"}, false, nil
	}
	return record.Messages, record.Original, nil
}

func (j *packJob) saveWarnings(db issueWriter) (int64, error) {
	if len(j.result.Skipped) == 0 {
		return writePackWarningValue(db, j.book.GID, "")
	}
	data, err := json.Marshal(packWarningRecord{Messages: j.result.Skipped, Original: j.keptOriginal})
	if err != nil {
		return 0, err
	}
	return writePackWarningValue(db, j.book.GID, string(data))
}

// Include the exact number of writes in the batch's reservation cache.
func writePackWarningValue(db issueWriter, gid, value string) (int64, error) {
	var result sql.Result
	var err error
	if value == "" {
		result, err = db.ExecContext(context.Background(), "DELETE FROM config WHERE key=?", packWarningKey+gid)
	} else {
		result, err = db.ExecContext(context.Background(), `INSERT INTO config(key,value,updated_at) VALUES(?,?,?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at
			WHERE value IS NOT excluded.value`, packWarningKey+gid, value, timestamp())
	}
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
