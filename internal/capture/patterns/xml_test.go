package patterns_test

import (
	"strings"
	"testing"
)

func TestRedactTheSecretsOfXML(t *testing.T) {
	runLeaks(t, []leak{
		{"an element", "<password>hunter2xyz</password>", "hunter2xyz"},
		{"the server of maven", "<server>\n  <id>repo</id>\n  <username>deploy</username>\n  <password>hunter2xyz</password>\n</server>", "hunter2xyz"},
		{"a property", `<property name="password" value="hunter2xyz"/>`, "hunter2xyz"},
		{"a string of android", `<string name="api_key">k3y-fake-value-123</string>`, "k3y-fake-value-123"},
		{"a plist", "<key>APIToken</key>\n\t<string>t0ken-fake-value</string>", "t0ken-fake-value"},
		{"nuget", `<add key="ClearTextPassword" value="hunter2xyz" />`, "hunter2xyz"},
		{"a namespace", "<ns:clientSecret>cl1ent-fake-secret</ns:clientSecret>", "cl1ent-fake-secret"},
		{"a tag beside a name that says nothing", `<password name="x">hunter2xyz</password>`, "hunter2xyz"},
		{"a key attribute", `<entry key="api_token">t0ken-fake-value</entry>`, "t0ken-fake-value"},
		{"a closing bracket in the text", "<password>a>b-fake-pass9</password>", "a>b-fake-pass9"},
		{"cdata", "<password><![CDATA[p<ss>w0rd-fake]]></password>", "p<ss>w0rd-fake"},
		{"cdata on lines", "<password><![CDATA[first-fake\nsecond-fake]]></password>", "first-fake\nsecond-fake"},
		{"an element after a cdata never closed", "<note><![CDATA[draft</note>\n<password>hunter2xyz</password>", "hunter2xyz"},
		{"an element after a cdata of another", "<note><![CDATA[a]]></note><password><![CDATA[hunter2xyz]]></password>", "hunter2xyz"},
		{
			"an element between two cdata", "<note><![CDATA[a]]>b</note><password>hunter2xyz</password><note><![CDATA[c]]></note>",
			"hunter2xyz",
		},
		{"a blank before the end of the closing tag", "<password>hunter2xyz</password >", "hunter2xyz"},
		{"the cdata of a plist", "<key>APIToken</key>\n<string><![CDATA[t0ken<fake>value]]></string>", "t0ken<fake>value"},
	})
	runRedacts(t, []redacts{
		{"a form", `<input type="password" name="password">`, `<input type="password" name="password">`},
		{"a policy", "<password-policy>strict-2</password-policy>", "<password-policy>strict-2</password-policy>"},
		{"a string of a label", `<string name="app_name">Remember 2</string>`, `<string name="app_name">Remember 2</string>`},
	})
}

func TestRedactXMLInATimeItsLengthBounds(t *testing.T) {
	runQuick(t, []quick{
		{"opened cdata", strings.Repeat("<x><![CDATA[", (64<<10)/12) + "]]></x>"},
		{"more opened cdata", repeated("<x><![CDATA[") + "]]></x>"},
		{"opened cdata of a secret", repeated("<password><![CDATA[") + "]]></password>"},
		{"opened cdata of a plist", repeated("<key>a</key><string><![CDATA[") + "]]></string>"},
		{"elements", repeated("<password>x</password>")},
	})
}
