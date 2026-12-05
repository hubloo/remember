package patterns_test

import "testing"

func TestRedactThePasswordsOfSQL(t *testing.T) {
	runLeaks(t, []leak{
		{"a user of postgres", "CREATE USER app WITH PASSWORD 'hunter2xyz';", "hunter2xyz"},
		{"a user altered", "ALTER USER x PASSWORD 'hunter2xyz'", "hunter2xyz"},
		{"an encrypted password", "ALTER ROLE app WITH ENCRYPTED PASSWORD 'hunter2xyz';", "hunter2xyz"},
		{"a user of mysql", "CREATE USER 'app'@'%' IDENTIFIED BY 'hunter2xyz';", "hunter2xyz"},
		{"a plugin of mysql", "ALTER USER 'root'@'localhost' IDENTIFIED WITH mysql_native_password BY 'hunter2xyz';", "hunter2xyz"},
		{"a password set", "SET PASSWORD FOR 'app'@'%' = 'hunter2xyz';", "hunter2xyz"},
		{"a user of oracle", "CREATE USER app IDENTIFIED BY hunter2xyz;", "hunter2xyz"},
		{"lower case", "create user app with password 'hunter2xyz';", "hunter2xyz"},
		{"an escaped quote", `CREATE USER app WITH PASSWORD 'hun\'ter2xyz';`, `ter2xyz`},
		{"an escaped double quote", `CREATE USER 'app'@'%' IDENTIFIED BY "hun\"ter2xyz";`, `ter2xyz`},
		{"a doubled quote", "CREATE USER app WITH PASSWORD 'hun''ter2xyz';", "ter2xyz"},
		{"a quote never closed", "CREATE USER app WITH PASSWORD 'hunter2xyz\nGRANT ALL", "hunter2xyz"},
		{"a statement on lines", "CREATE USER app\n  WITH\n  PASSWORD\n    'hunter2xyz';", "hunter2xyz"},
		{"a backslash before the closing quote", `CREATE USER app WITH PASSWORD 'hunter2xyz\'; GRANT ALL ON app TO app;`, "hunter2xyz"},
		{"an escape string", `CREATE USER app WITH PASSWORD E'hun\'ter2xyz';`, "ter2xyz"},
		{"a quote never closed that starts like a variable", "CREATE USER app WITH PASSWORD '$ecr3t-fake\nGRANT ALL", "$ecr3t-fake"},
		{"a password after a refused one", "ALTER USER a PASSWORD $1; ALTER USER b PASSWORD 'hunter2xyz';", "hunter2xyz"},
		{"identified on lines", "ALTER USER 'app'@'%'\n  IDENTIFIED WITH caching_sha2_password\n  BY\n  'hunter2xyz';", "hunter2xyz"},
		{"a login of sql server", "ALTER LOGIN app WITH PASSWORD=N'hunter2xyz'", "hunter2xyz"},
		{"a login of sql server with blanks", "CREATE LOGIN app WITH PASSWORD = N'hunter2xyz', CHECK_POLICY = OFF", "hunter2xyz"},
		{"a unicode string of postgres", "ALTER ROLE app PASSWORD U&'hunter2xyz'", "hunter2xyz"},
		{"a dollar quote", "ALTER ROLE app PASSWORD $$hunter2xyz$$;", "hunter2xyz"},
		{"a tagged dollar quote", "ALTER ROLE app PASSWORD $pw$hunter2xyz$pw$;", "hunter2xyz"},
		{"the password function of mysql", "SET PASSWORD FOR 'app'@'%' = PASSWORD('hunter2xyz');", "hunter2xyz"},
		{"the password function after using", "ALTER USER app IDENTIFIED WITH mysql_native_password USING PASSWORD('hunter2xyz');", "hunter2xyz"},
		{"a quoted plugin", "CREATE USER 'app'@'%' IDENTIFIED WITH 'caching_sha2_password' BY 'hunter2xyz';", "hunter2xyz"},
		{"a column of an insert", "INSERT INTO users (email, password) VALUES ('a@example.com', 'hunter2xyz');", "hunter2xyz"},
		{"rows of an insert", "INSERT INTO users (password, email) VALUES ('hunter1abc', 'a@example.com'), ('hunter2xyz', 'b@example.com');", "hunter2xyz"},
	})
	insert := "INSERT INTO users (email, password) VALUES ('a@example.com', "
	runLeaks(t, []leak{
		{"a national string of an insert", insert + "N'hunter2xyz');", "hunter2xyz"},
		{"a unicode string of an insert", insert + "U&'hunter2xyz');", "hunter2xyz"},
		{"a dollar quote of an insert", insert + "$$hunter2xyz$$);", "hunter2xyz"},
		{"an escape string of an insert", insert + `E'hun\'ter2xyz');`, "ter2xyz"},
		{"an escaped quote of an insert", insert + `'hun\'ter2xyz');`, "ter2xyz"},
		{"a value of an insert on lines", insert + "'hunter2xyz\nsecond line');", "second line"},
		{"a cast in an insert", insert + "'hunter2xyz'::text);", "hunter2xyz"},
		{"a collation in an insert", insert + "'hunter2xyz' COLLATE \"C\");", "hunter2xyz"},
		{"a call in an insert", insert + "crypt('hunter2xyz', gen_salt('bf')));", "hunter2xyz"},
		{"an insert cut short", insert + "'hunter2xyz", "hunter2xyz"},
		{"an insert ignore", "INSERT IGNORE INTO users (email, password) VALUES ('a@example.com', 'hunter2xyz');", "hunter2xyz"},
		{"a replace", "REPLACE INTO users (email, password) VALUES ('a@example.com', 'hunter2xyz');", "hunter2xyz"},
		{"an insert or replace", "INSERT OR REPLACE INTO users (email, password) VALUES ('a@example.com', 'hunter2xyz');", "hunter2xyz"},
		{"a value of mysql", "INSERT INTO users (email, password) VALUE ('a@example.com', 'hunter2xyz');", "hunter2xyz"},
		{"a row that can't be read", "INSERT INTO users (email, password) VALUES ('it's', 'hunter2xyz');", "hunter2xyz"},
	})
	runRedacts(t, []redacts{
		{"the cast of a value", insert + "'hunter2xyz'::text);", insert + "'[redacted password]'::text);"},
		{"a value on lines", insert + "'hunter2xyz\nsecond line');", insert + "'[redacted password]');"},
		{
			"a row that can't be read", "INSERT INTO users (email, password) VALUES ('it's', 'hunter2xyz');\nSELECT 1;",
			"INSERT INTO users (email, password) VALUES ('[redacted password]\nSELECT 1;",
		},
		{"a row without a secret that can't be read", "INSERT INTO t (a, b) VALUES ('it's', 'x');", "INSERT INTO t (a, b) VALUES ('it's', 'x');"},
	})
	runRedacts(t, []redacts{
		{"a parameter", "UPDATE users SET password = ? WHERE id = ?", "UPDATE users SET password = ? WHERE id = ?"},
		{"a parameter of postgres", "ALTER USER app WITH PASSWORD $1", "ALTER USER app WITH PASSWORD $1"},
		{
			"a backslash that ends a password", `CREATE USER app WITH PASSWORD 'hunter2xyz\'; GRANT ALL ON app TO app;`,
			`CREATE USER app WITH PASSWORD '[redacted password]'; GRANT ALL ON app TO app;`,
		},
		{"an escaped quote of mysql", `IDENTIFIED BY 'hun\'ter2xyz';`, `IDENTIFIED BY '[redacted password]';`},
		{"an escape string", `PASSWORD E'hun\'ter2xyz';`, `PASSWORD E'[redacted password]';`},
		{
			"a column of an insert", "INSERT INTO users (email, password) VALUES ('a@example.com', 'hunter2xyz');",
			"INSERT INTO users (email, password) VALUES ('a@example.com', '[redacted password]');",
		},
		{
			"an insert of a hash", "INSERT INTO users (email, password_hash) VALUES ('a@example.com', 'x');",
			"INSERT INTO users (email, password_hash) VALUES ('a@example.com', 'x');",
		},
	})
}
