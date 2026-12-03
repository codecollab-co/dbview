package settings

import "regexp"

// fontChars allows the characters of a CSS font list and nothing that could close a rule or load a file.
var fontChars = regexp.MustCompile(`^[A-Za-z0-9 ,'"._-]*$`)

const editorGroup = "editor"

// editorKeys are the options of the SQL editor, the ones the reference app lets a user change.
var editorKeys = []Key{
	{Name: "editor.theme", Kind: Enum, Default: "auto", Choices: []string{"auto", "light", "dark"}, Group: editorGroup, Title: "Editor theme", Description: "Colours of the editor: auto follows the app theme."},
	{Name: "editor.fontFamily", Kind: Text, Default: "", AllowedChars: fontChars, Group: editorGroup, Title: "Font family", Description: "Font list for the editor, for example \"JetBrains Mono\", monospace. Empty uses the default."},
	{Name: "editor.customFont", Kind: Text, Default: "", AllowedChars: fontChars, Group: editorGroup, Title: "Custom font", Description: "A font name tried before the font family."},
	{Name: "editor.fontSize", Kind: Int, Default: "13", Min: 8, Max: 40, Group: editorGroup, Title: "Font size", Description: "Editor font size in pixels."},
	{Name: "editor.lineHeight", Kind: Float, Default: "1.6", FMin: 1, FMax: 3, Group: editorGroup, Title: "Line height", Description: "Line height as a multiple of the font size."},
	{Name: "editor.tabSize", Kind: Int, Default: "4", Min: 1, Max: 16, Group: editorGroup, Title: "Tab size", Description: "Spaces a tab stands for."},
	{Name: "editor.lineNumbers", Kind: Bool, Default: "true", Group: editorGroup, Title: "Line numbers", Description: "Show line numbers."},
	{Name: "editor.minimap", Kind: Bool, Default: "false", Group: editorGroup, Title: "Minimap", Description: "Show the minimap."},
	{Name: "editor.wordWrap", Kind: Bool, Default: "false", Group: editorGroup, Title: "Word wrap", Description: "Wrap long lines."},
	{Name: "editor.folding", Kind: Bool, Default: "true", Group: editorGroup, Title: "Code folding", Description: "Allow folding blocks."},
	{Name: "editor.lineHighlight", Kind: Enum, Default: "line", Choices: []string{"none", "gutter", "line", "all"}, Group: editorGroup, Title: "Line highlight", Description: "How the current line is marked."},
	{Name: "editor.keywordCase", Kind: Enum, Default: "upper", Choices: []string{"upper", "lower", "keep"}, Group: editorGroup, Title: "Keyword case", Description: "Case of keywords that the editor and Format SQL write."},
	{Name: "editor.qualifiedCompletion", Kind: Bool, Default: "false", Group: editorGroup, Title: "Qualified completion", Description: "Complete names with their schema and table."},
	{Name: "editor.continueOnError", Kind: Bool, Default: "false", Group: editorGroup, Title: "Continue after an error", Description: "Keep running the rest of a script when a statement fails."},
	{Name: "editor.tableDdl", Kind: Enum, Default: "hover", Choices: []string{"hover", "cmd-click", "off"}, Group: editorGroup, Title: "Show table DDL", Description: "When a table name shows its definition."},
	{Name: "editor.acceptKey", Kind: Enum, Default: "enter", Choices: []string{"enter", "tab"}, Group: editorGroup, Title: "Accept completion with", Description: "Key that accepts the highlighted completion."},
	{Name: "editor.stickyScroll", Kind: Int, Default: "0", Min: 0, Max: 45, Group: editorGroup, Title: "Sticky scroll lines", Description: "Lines of context kept at the top of the editor; 0 turns it off."},
}
