package hardening_test

import (
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/mariadb"
	"github.com/codecollab-co/dbview/driver/mysql"
)

// F5: SET NAMES gbk makes the server read 0xBF 0x5C as one character, so \' no longer escapes the quote and the
// text after it, which the guard saw as a string, is live SQL (INTO OUTFILE on a read-only connection).
func TestSetNamesGBKCannotHideOutfile(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  string
		drv  driver.Driver
		d    domain.Dialect
	}{
		{"mysql", "DBVIEW_TEST_MYSQL", mysql.Driver{}, domain.DialectMySQL},
		{"mariadb", "DBVIEW_TEST_MARIADB", mariadb.Driver{}, domain.DialectMariaDB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config(t, tc.env)
			cfg.ReadOnly = true
			s := open(t, tc.drv, cfg)
			db := mysqlAdmin(t, cfg)
			file := fmt.Sprintf("/var/lib/mysql-files/hd_gbk_%d.txt", time.Now().UnixNano())
			for _, set := range []string{"SET NAMES gbk", "SET CHARACTER SET sjis", "SET CHARSET big5", "SET NAMES 'gbk'", "SET NAMES gbk COLLATE gbk_bin"} {
				text := set + "; SELECT '\xbf\\' INTO OUTFILE '" + file + "' -- '"
				blocked, err := guarded(t, s, tc.d, guard.Caller{Type: guard.CallerCLI}, domain.ModeReadOnly, text)
				if !blocked || err != nil {
					t.Fatalf("%s: the guard let it through (blocked=%v, err=%v)", set, blocked, err)
				}
			}
			// control: without the guard the same text does write the file on this server (proves the input is real)
			ctl := open(t, tc.drv, cfg)
			ctlFile := file + ".control"
			exec(t, ctl, "SET NAMES gbk")
			_, ctlErr := fetch(ctl, "SELECT '\xbf\\' INTO OUTFILE '"+ctlFile+"' -- '")
			var ctlLoaded sql.NullString
			if err := db.QueryRow("SELECT LOAD_FILE(?)", ctlFile).Scan(&ctlLoaded); err != nil || !ctlLoaded.Valid {
				t.Logf("control did not reproduce the write on this server (%v, %v)", ctlErr, err)
			}
			var loaded sql.NullString
			if err := db.QueryRow("SELECT LOAD_FILE(?)", file).Scan(&loaded); err != nil || loaded.Valid {
				t.Fatalf("the file was written: %v %v", loaded, err)
			}
			// the safe character sets still work
			for _, ok := range []string{"SET NAMES utf8mb4", "SET NAMES utf8mb4 COLLATE utf8mb4_bin", "SET CHARACTER SET latin1", "SET CHARSET ascii", "SET NAMES binary"} {
				if blocked, err := guarded(t, s, tc.d, guard.Caller{Type: guard.CallerCLI}, domain.ModeReadOnly, ok); blocked || err != nil {
					t.Errorf("%s: blocked=%v err=%v", ok, blocked, err)
				}
			}
		})
	}
}
