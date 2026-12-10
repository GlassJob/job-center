package mysql

// likePat 生成 SQL LIKE 模式。
func likePat(kw string) string {
	return "%" + kw + "%"
}

// asUTF8 将 ascii_bin 等列转为 utf8mb4，避免中文参数触发
// Error 3988 (Conversion from collation utf8mb4 into ascii_bin impossible)。
func asUTF8(col string) string {
	return "CONVERT(" + col + " USING utf8mb4)"
}
