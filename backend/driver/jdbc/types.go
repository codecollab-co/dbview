package jdbc

import (
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// SQLServer is Microsoft SQL Server through mssql-jdbc.
var SQLServer = Spec{
	Type: driver.DatabaseType{ID: "mssql", Name: "SQL Server", DefaultPort: 1433, Dialect: domain.DialectMSSQL,
		// Never listed: encrypt, trustServerCertificate, hostNameInCertificate, trustStore*, keyStore*, serverCertificate,
		// socketFactoryClass, integratedSecurity, authentication*, jaas*: they weaken TLS or load files and classes.
		OptionKeys: []string{"applicationName", "applicationIntent", "instanceName", "loginTimeout", "lockTimeout", "queryTimeout",
			"packetSize", "sendStringParametersAsUnicode", "selectMethod", "responseBuffering", "language", "workstationID",
			"multiSubnetFailover", "transparentNetworkIPResolution"}},
	DriverID: "mssql",
	Source: &Source{
		Group: "com.microsoft.sqlserver", Artifact: "mssql-jdbc", Version: "13.6.3.jre11",
		SHA256: "68d62bf746aebd53379d85d98dcf52f71c1ea959341f3e649bd15eedd43964a6",
	},
	URL:   "jdbc:sqlserver://{host}:{port}",
	Props: map[string]string{"databaseName": "{database}", "applicationName": "DBView", "loginTimeout": "15"},
	// mssql-jdbc only knows encrypt true or false; it cannot "try" TLS, so prefer and require both encrypt.
	TLS: map[domain.TLSMode]map[string]string{
		domain.TLSDisable:    {"encrypt": "false"},
		domain.TLSPrefer:     {"encrypt": "true", "trustServerCertificate": "true"},
		domain.TLSRequire:    {"encrypt": "true", "trustServerCertificate": "true"},
		domain.TLSVerifyFull: {"encrypt": "true", "trustServerCertificate": "false"},
	},
	// There is no way to make a SQL Server connection read-only (ApplicationIntent only routes); the
	// driver checks statements itself and the database account is the real protection.
	NativeReadOnly: false,
	CancelOnClose:  true,
	Errors: map[int]errs.Code{
		102: errs.SyntaxError, 105: errs.SyntaxError, 156: errs.SyntaxError, 170: errs.SyntaxError, 207: errs.NotFound, 208: errs.NotFound,
		911: errs.NotFound,
		// 2812: a statement that starts with an unknown word is run as a procedure name, so a mistyped keyword (SELEC 1) ends up here.
		2812: errs.SyntaxError, 2601: errs.ConstraintViolation, 2627: errs.ConstraintViolation,
		515: errs.ConstraintViolation, 547: errs.ConstraintViolation, 18456: errs.AuthFailed, 18451: errs.AuthFailed, 18452: errs.AuthFailed,
		229: errs.PermissionDenied, 230: errs.PermissionDenied, 262: errs.PermissionDenied, 297: errs.PermissionDenied, 300: errs.PermissionDenied,
		2714: errs.Conflict, 1205: errs.DatabaseError,
	},
	SystemSchemas: []string{"guest", "db_owner", "db_accessadmin", "db_securityadmin", "db_ddladmin", "db_backupoperator",
		"db_datareader", "db_datawriter", "db_denydatareader", "db_denydatawriter"},
}

// Oracle is Oracle Database through ojdbc17 (thin driver). Database is the service name.
var Oracle = Spec{
	Type: driver.DatabaseType{ID: "oracle", Name: "Oracle", DefaultPort: 1521, Dialect: domain.DialectOracle,
		// Never listed: oracle.net.ssl_*, javax.net.ssl.*, oracle.net.wallet_location, oracle.net.tns_admin, oracle.jdbc.* classes.
		OptionKeys: []string{"oracle.net.CONNECT_TIMEOUT", "oracle.net.READ_TIMEOUT", "oracle.jdbc.ReadTimeout", "oracle.jdbc.defaultRowPrefetch",
			"oracle.jdbc.timezoneAsRegion", "v$session.program"}},
	DriverID: "oracle",
	Source: &Source{
		Group: "com.oracle.database.jdbc", Artifact: "ojdbc17", Version: "23.26.4.0.0",
		SHA256: "2ba32dbf0a3a51f5690416c1225f26a5f9c190589bf9a23c8c1b54b9aaef167e",
	},
	URL: "jdbc:oracle:thin:@//{host}:{port}/{database}",
	// TLS needs the tcps protocol. Untested: no TLS listener was available.
	TLSURL: map[domain.TLSMode]string{
		domain.TLSRequire:    "jdbc:oracle:thin:@tcps://{host}:{port}/{database}",
		domain.TLSVerifyFull: "jdbc:oracle:thin:@tcps://{host}:{port}/{database}",
	},
	Props: map[string]string{
		"oracle.net.CONNECT_TIMEOUT":   "15000",
		"oracle.jdbc.timezoneAsRegion": "false", // avoids ORA-01882 when the server's region is unknown to the driver
		"v$session.program":            "DBView",
		"remarksReporting":             "true", // without it getColumns and getTables report no comments
	},
	TLS: map[domain.TLSMode]map[string]string{
		domain.TLSVerifyFull: {"oracle.net.ssl_server_dn_match": "true"},
	},
	NativeReadOnly: false,
	NoCatalogs:     true,
	StripSemicolon: true,
	Page:           "SELECT * FROM ({sql}) dbview_page OFFSET {offset} ROWS FETCH NEXT {limit} ROWS ONLY",
	Errors:         oracleErrors(),
	SystemSchemas: []string{"ANONYMOUS", "APPQOSSYS", "AUDSYS", "CTXSYS", "DBSFWUSER", "DBSNMP", "DGPDB_INT", "DIP", "DVF", "DVSYS",
		"GGSYS", "GSMADMIN_INTERNAL", "GSMCATUSER", "GSMROOTUSER", "GSMUSER", "LBACSYS", "MDDATA", "MDSYS", "OJVMSYS", "OLAPSYS",
		"ORACLE_OCM", "ORDDATA", "ORDPLUGINS", "ORDSYS", "OUTLN", "REMOTE_SCHEDULER_AGENT", "SI_INFORMTN_SCHEMA", "SYS$UMF", "SYSBACKUP",
		"SYSDG", "SYSKM", "SYSRAC", "WMSYS", "XDB", "XS$NULL", "PUBLIC"},
}

func oracleErrors() map[int]errs.Code {
	m := map[int]errs.Code{
		1: errs.ConstraintViolation, 1400: errs.ConstraintViolation, 1407: errs.ConstraintViolation, 2290: errs.ConstraintViolation,
		2291: errs.ConstraintViolation, 2292: errs.ConstraintViolation, 2437: errs.ConstraintViolation,
		904: errs.NotFound, 942: errs.NotFound, 4043: errs.NotFound, 1918: errs.NotFound, 2289: errs.NotFound, 31603: errs.NotFound, // 31603: DBMS_METADATA found no such object
		955: errs.Conflict, 1430: errs.Conflict,
		990: errs.PermissionDenied, 1031: errs.PermissionDenied, 1950: errs.PermissionDenied,
		1017: errs.AuthFailed, 28000: errs.AuthFailed, 28001: errs.AuthFailed, 1005: errs.AuthFailed,
		12541: errs.ConnFailed, 12514: errs.ConnFailed, 12505: errs.ConnFailed, 12170: errs.ConnFailed, 12545: errs.ConnFailed,
		17002: errs.ConnFailed, 17008: errs.ConnFailed, 17410: errs.ConnFailed,
		1013: errs.Cancelled, 1456: errs.ReadonlyBlocked,
	}
	for c := 900; c <= 999; c++ { // ORA-009xx: statement not understood
		if _, set := m[c]; !set {
			m[c] = errs.SyntaxError
		}
	}
	m[1756], m[1747] = errs.SyntaxError, errs.SyntaxError
	return m
}

// H2 and HSQLDB are Java databases the bridge can reach over their server protocols. They are the
// bridge's own test databases (both also run inside the sidecar, so no server is needed) and are not
// registered in the app: the Guard has no H2 or HSQLDB rules, and H2 has file and script functions
// (CSVWRITE, RUNSCRIPT, LINK_SCHEMA) that the PostgreSQL rules do not know. They use those rules for now.
var (
	H2 = Spec{
		Type:     driver.DatabaseType{ID: "h2", Name: "H2", DefaultPort: 9092, Dialect: domain.DialectPostgres},
		DriverID: "h2",
		Source: &Source{
			Group: "com.h2database", Artifact: "h2", Version: "2.5.252",
			SHA256: "90b11dc413da82070ef15fc943282c1408e6ffd34fa68998335fea8603b5ff20",
		},
		URL:  "jdbc:h2:tcp://{host}:{port}/{database}",
		Page: "SELECT * FROM ({sql}) dbview_page OFFSET {offset} ROWS FETCH NEXT {limit} ROWS ONLY",
	}
	HSQLDB = Spec{
		Type:     driver.DatabaseType{ID: "hsqldb", Name: "HSQLDB", DefaultPort: 9001, Dialect: domain.DialectPostgres},
		DriverID: "hsqldb",
		Source: &Source{
			Group: "org.hsqldb", Artifact: "hsqldb", Version: "2.7.4",
			SHA256: "5fab2bb4384ac06b762638c8fa2740c944b8d080e4796c0c6c2af8b90dd4e5ad",
		},
		URL:            "jdbc:hsqldb:hsql://{host}:{port}/{database}",
		Page:           "SELECT * FROM ({sql}) dbview_page OFFSET {offset} ROWS FETCH NEXT {limit} ROWS ONLY",
		NativeReadOnly: true,
		Errors:         map[int]errs.Code{-5501: errs.NotFound}, // 42501 here means "object not found or no privilege"
	}
)
