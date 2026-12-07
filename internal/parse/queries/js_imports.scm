(import_statement source: (string (string_fragment) @module))
(export_statement source: (string (string_fragment) @module))
(call_expression function: (identifier) @fn arguments: (arguments (string (string_fragment) @module)) (#eq? @fn "require"))
