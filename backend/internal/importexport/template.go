// SPDX-License-Identifier: AGPL-3.0-only

// Package importexport implements the Excel/CSV data-dictionary round-trip:
// export every discovered table/column as a spreadsheet a business user can
// fill in offline, then import it back with validation against the live
// schema. See docs on Row for how table-level and column-level mapping
// fields share one flat sheet.
package importexport

var Header = []string{
	"schema_name", "table_name", "column_name",
	"business_label", "category_position", "description", "is_monitored",
}

// Row is one line of the template. A blank ColumnName means the row
// describes the table itself (business_label/category_position/description/
// is_monitored map to table_mappings); a non-blank ColumnName means the row
// describes one column of that table (business_label/is_monitored map to
// column_mappings — category_position/description don't apply at column
// granularity and are left blank on those rows). This keeps both levels of
// the spec's mapping model in a single flat sheet non-technical users can
// fill in without needing two separate files.
type Row struct {
	SchemaName       string
	TableName        string
	ColumnName       string
	BusinessLabel    string
	CategoryPosition string
	Description      string
	IsMonitored      bool

	// Problem says why the line cannot be used, for example an unknown word in is_monitored.
	// Guessing "no" there would silently stop watching the table.
	Problem string
}

// QualifiedTableName matches adapters.TableMetadata.QualifiedName() so
// exported/imported rows can be looked up against live metadata.
func (r Row) QualifiedTableName() string {
	if r.SchemaName == "" {
		return r.TableName
	}
	return r.SchemaName + "." + r.TableName
}

func (r Row) IsTableRow() bool {
	return r.ColumnName == ""
}
