package guard

import "strings"

// classifyOracle is the Oracle rule set, default deny.
//
// Oracle runs one statement per call, but a PL/SQL block (BEGIN ... END;) contains
// semicolons, so the splitter cuts it into pieces; every piece must be a statement
// on its own that is allowed, which a block never is. Packages that reach outside
// the database (DBMS_*, UTL_*) make any statement admin.
func classifyOracle(toks []token, w []string) Kind {
	kind := KindUnknown
	switch w[0] {
	case "SELECT":
		kind = KindRead
		for i, x := range w {
			if x == "FOR" && i+1 < len(w) && w[i+1] == "UPDATE" {
				kind = KindWrite // takes row locks
			}
		}
	case "WITH":
		kind = KindRead
		for _, x := range w {
			if x == "FUNCTION" || x == "PROCEDURE" {
				kind = KindUnknown // PL/SQL declared inside the query
			}
		}
	case "EXPLAIN":
		// EXPLAIN PLAN FOR never runs the statement.
		if len(w) > 2 && w[1] == "PLAN" {
			return KindRead
		}
	case "COMMIT", "ROLLBACK", "SAVEPOINT":
		kind = KindRead
	case "BEGIN":
		if len(w) == 1 && len(toks) == 1 {
			kind = KindRead // a bare BEGIN is a transaction start the driver handles; a block has more
		} else {
			kind = KindWrite
		}
	case "END":
		if len(w) == 1 {
			kind = KindRead
		}
	case "SET":
		// SET TRANSACTION READ ONLY keeps the session read-only; the other forms (READ WRITE, ROLE, CONSTRAINTS) do not.
		kind = KindAdmin
		if len(w) > 3 && w[1] == "TRANSACTION" && w[2] == "READ" && w[3] == "ONLY" {
			kind = KindRead
		}
	case "INSERT", "UPDATE", "DELETE", "MERGE", "CALL", "LOCK", "DECLARE", "EXEC", "EXECUTE":
		kind = KindWrite
	case "CREATE", "DROP", "ALTER", "RENAME", "COMMENT", "TRUNCATE":
		kind = KindDDL
		if oracleAdminObject(w) {
			kind = KindAdmin
		}
		if len(w) > 2 && w[0] == "ALTER" && w[1] == "SESSION" && w[2] == "SET" && oracleHarmlessSession(toks) {
			kind = KindRead // output formatting only
		}
	case "GRANT", "REVOKE", "ANALYZE", "AUDIT", "NOAUDIT", "FLASHBACK", "PURGE", "ASSOCIATE", "DISASSOCIATE", "ADMINISTER":
		kind = KindAdmin
	}
	// Quoted names count here: "HTTPURITYPE" in quotes is the same type, because the name is already upper case.
	for _, t := range toks {
		if t.kind == tokQuoted && oracleReachesOut(strings.ToUpper(t.text)) {
			kind = worse(kind, KindAdmin)
		}
	}
	for _, x := range w {
		if oracleReachesOut(x) {
			kind = worse(kind, KindAdmin)
		}
		switch x {
		case "INSERT", "UPDATE", "DELETE", "MERGE":
			if w[0] == "SELECT" || w[0] == "WITH" {
				kind = worse(kind, KindWrite) // a data-changing keyword inside a read: refuse
			}
		case "NEXTVAL":
			kind = worse(kind, KindWrite) // advances a sequence
		}
	}
	return kind
}

// oracleReachesOut names the packages and object types that open network connections, read files or run code
// outside the statement: DBMS_* and UTL_* packages, and the URI types, which fetch a URL when their method runs.
func oracleReachesOut(name string) bool {
	if strings.HasPrefix(name, "DBMS_") || strings.HasPrefix(name, "UTL_") {
		return true
	}
	switch name {
	case "SDO_UTIL", "HTTPURITYPE", "DBURITYPE", "XDBURITYPE", "URIFACTORY", "SDO_GEOR_UTL", "ORD_DICOM", "ORDIMAGE", "ORDDOC", "ORDAUDIO", "ORDVIDEO":
		return true
	}
	return false
}

// oracleAdminObject reports whether CREATE, ALTER or DROP names an account or server-level object.
func oracleAdminObject(w []string) bool {
	for i := 1; i < len(w) && i < 4; i++ {
		switch w[i] {
		case "USER", "ROLE", "DATABASE", "PLUGGABLE", "PROFILE", "TABLESPACE", "DIRECTORY", "PUBLIC", "SYSTEM", "RESOURCE",
			"CONTEXT", "AUDIT", "LOCKDOWN", "LIBRARY", "JAVA", "EDITION", "PFILE", "SPFILE", "CONTROLFILE", "DISKGROUP", "SESSION":
			return true
		case "TABLE", "VIEW", "INDEX", "SEQUENCE", "SYNONYM", "TRIGGER", "PROCEDURE", "FUNCTION", "PACKAGE", "TYPE", "MATERIALIZED":
			return false
		}
	}
	return false
}

// oracleHarmlessSession reports whether every option set by ALTER SESSION SET (name = value ...) only formats output.
func oracleHarmlessSession(toks []token) bool {
	seen := 0
	for i := 0; i+1 < len(toks); i++ {
		if toks[i].kind == tokWord && toks[i+1].kind == tokPunct && toks[i+1].text == "=" {
			n := toks[i].text
			if !strings.HasPrefix(n, "NLS_") && n != "TIME_ZONE" && n != "CURRENT_SCHEMA" {
				return false
			}
			seen++
		}
	}
	return seen > 0
}
