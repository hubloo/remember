package patterns_test

import "testing"

func TestRedactTheValueBesideASecretName(t *testing.T) {
	runLeaks(t, []leak{
		{"the env of a kubernetes container", "env:\n- name: DB_PASSWORD\n  value: \"hunter2xyz\"\n- name: DEBUG\n  value: \"1\"\n", "hunter2xyz"},
		{"an indented env", "        env:\n          - name: API_TOKEN\n            value: t0ken-fake-value\n", "t0ken-fake-value"},
		{"the environment of an ecs task", `{"environment":[{"name":"DB_PASSWORD","value":"hunter2xyz"}]}`, "hunter2xyz"},
		{"an environment of terraform", `environment = [{ name = "DB_PASSWORD", value = "hunter2xyz" }]`, "hunter2xyz"},
		{"an environment of terraform on lines", "environment = [\n  {\n    name  = \"DB_PASSWORD\"\n    value = \"hunter2xyz\"\n  },\n]", "hunter2xyz"},
		{"a variable of postman", `{"key":"token","value":"p0stman-fake-token","type":"string"}`, "p0stman-fake-token"},
		{"the value before the name", `{"value": "hunter2xyz", "name": "DB_PASSWORD"}`, "hunter2xyz"},
		{"a json string", `"{\"name\":\"DB_PASSWORD\",\"value\":\"hunter2xyz\"}"`, "hunter2xyz"},
		{"an output of terraform", `{"db_password":{"sensitive":true,"type":"string","value":"hunter2xyz"}}`, "hunter2xyz"},
		{"the secrets of an object", `{"secrets":{"stripe":"str1pe-fake-value"}}`, "str1pe-fake-value"},
		{"the secrets of yaml", "secrets:\n  stripe: str1pe-fake-value\n  github: g1thub-fake-value\n", "str1pe-fake-value"},
		{"the cookies of playwright", `{"cookies":[{"name":"sessionid","value":"s3ss10n-fake-value","domain":"example.com"}]}`, "s3ss10n-fake-value"},
		{"the cookies of a har", "\"cookies\": [\n  {\"name\": \"sid\", \"value\": \"s1d-fake-value\"}\n]", "s1d-fake-value"},
		{"a scalar below its key", "db:\n  password:\n    hunter2xyz\n  user: app\n", "hunter2xyz"},
		{"a scalar below a key and a blank", "password :\n  hunter2xyz\n", "hunter2xyz"},
	})
	runRedacts(t, []redacts{
		{
			"the next variable of an env", "env:\n- name: DB_PASSWORD\n  valueFrom:\n    secretKeyRef:\n      name: db\n      key: password\n- name: DEBUG\n  value: \"1\"\n",
			"env:\n- name: DB_PASSWORD\n  valueFrom:\n    secretKeyRef:\n      name: db\n      key: password\n- name: DEBUG\n  value: \"1\"\n",
		},
		{"a variable that holds no secret", `{"name": "LOG_LEVEL", "value": "debug"}`, `{"name": "LOG_LEVEL", "value": "debug"}`},
		{
			"the names of the secrets of a service", "services:\n  app:\n    secrets:\n      - db_password\n",
			"services:\n  app:\n    secrets:\n      - db_password\n",
		},
		{"the lines after a scalar", "password:\n  hunter2xyz\nuser: app\n", "password:\n  [redacted password]\nuser: app\n"},
		{
			"the files of the secrets of compose", "secrets:\n  db_password:\n    file: ./db_password.txt\n",
			"secrets:\n  db_password:\n    file: ./db_password.txt\n",
		},
		{
			"the type of an output of terraform", `{"api_token":{"sensitive":true,"type":"string","value":"t0ken-fake-value"}}`,
			`{"api_token":{"sensitive":true,"type":"string","value":"[redacted token]"}}`,
		},
	})
}
