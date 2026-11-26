package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
)

type table struct {
	fields   []*column
	keyfield string
}
type column struct {
	Field   string
	Type    string
	Null    string
	Key     string
	Default sql.NullString
	Extra   string
}

func NewDBExplorer(db *sql.DB) (http.Handler, error) {
	// тут вы пишете код
	// обращаю ваше внимание - в этом задании запрещены глобальные переменные
	rows, err := db.Query(`SHOW TABLES`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tables := make([]string, 0)
	tablesMap := make(map[string]*table)
	for rows.Next() {
		tableName := ""
		err := rows.Scan(&tableName)
		if err != nil {
			return nil, err
		}
		tables = append(tables, tableName)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for _, tableName := range tables {

		columns, err := db.Query(fmt.Sprintf("SHOW COLUMNS FROM `%s`", strings.ReplaceAll(tableName, "`", "``")))
		if err != nil {
			return nil, err
		}
		defer columns.Close()
		table := table{
			fields:   make([]*column, 0),
			keyfield: "",
		}
		for columns.Next() {
			column := column{}
			err := columns.Scan(&column.Field, &column.Type, &column.Null, &column.Key, &column.Default, &column.Extra)
			if err != nil {
				return nil, err
			}
			table.fields = append(table.fields, &column)
			if column.Key == "PRI" {
				table.keyfield = column.Field
			}
		}
		if err := columns.Err(); err != nil {
			return nil, err
		}
		tablesMap[tableName] = &table
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		url := strings.Trim(r.URL.Path, "/")
		urlSplit := strings.Split(url, "/")
		if url == "" && r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			payload := map[string]any{
				"response": map[string]any{
					"tables": tables,
				},
			}
			if err := json.NewEncoder(w).Encode(payload); err != nil {
				return
			}
			return
		}

		if _, ok := tablesMap[urlSplit[0]]; ok {
			switch r.Method {
			case http.MethodGet:
				{
					if len(urlSplit) == 1 {
						limitValue, err := strconv.Atoi(r.URL.Query().Get("limit"))
						if err != nil || limitValue < 0 {
							limitValue = 5
						}
						offsetValue, err := strconv.Atoi(r.URL.Query().Get("offset"))
						if err != nil || offsetValue < 0 {
							offsetValue = 0
						}
						rows, err := db.Query(fmt.Sprintf("SELECT * FROM `%s` ORDER BY `%s` LIMIT ? OFFSET ?",
							strings.ReplaceAll(urlSplit[0], "`", "``"), strings.ReplaceAll(tablesMap[urlSplit[0]].keyfield, "`", "``")),
							limitValue, offsetValue)
						if err != nil {
							mesErr(w, err, http.StatusInternalServerError)
							return
						}
						defer rows.Close()

						result := make([]map[string]any, 0)
						for rows.Next() {
							record, err := readRecord(rows, tablesMap[urlSplit[0]].fields)
							if err != nil {
								mesErr(w, err, http.StatusInternalServerError)
								return
							}
							result = append(result, record)
						}
						if err := rows.Err(); err != nil {
							mesErr(w, err, http.StatusInternalServerError)
							return
						}
						w.Header().Set("Content-Type", "application/json")
						payload := map[string]any{
							"response": map[string]any{
								"records": result,
							},
						}
						if err := json.NewEncoder(w).Encode(payload); err != nil {
							return
						}
						return
					} else if len(urlSplit) == 2 {
						rows, err := db.Query(fmt.Sprintf("SELECT * FROM `%s` WHERE `%s` = ?",
							strings.ReplaceAll(urlSplit[0], "`", "``"), strings.ReplaceAll(tablesMap[urlSplit[0]].keyfield, "`", "``")),
							urlSplit[1])
						if err != nil {
							mesErr(w, err, http.StatusInternalServerError)
							return
						}
						defer rows.Close()
						if !rows.Next() {
							if err := rows.Err(); err != nil {
								mesErr(w, err, http.StatusInternalServerError)
								return
							}
							w.Header().Set("Content-Type", "application/json")
							w.WriteHeader(http.StatusNotFound)
							if err := json.NewEncoder(w).Encode(map[string]string{"error": "record not found"}); err != nil {
								return
							}
							return

						}
						record, err := readRecord(rows, tablesMap[urlSplit[0]].fields)
						if err != nil {
							mesErr(w, err, http.StatusInternalServerError)
							return
						}
						w.Header().Set("Content-Type", "application/json")
						payload := map[string]any{
							"response": map[string]any{
								"record": record,
							},
						}
						if err := json.NewEncoder(w).Encode(payload); err != nil {
							return
						}
						return
					} else {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusBadRequest)
						if err := json.NewEncoder(w).Encode(map[string]string{"error": "unknown request"}); err != nil {
							return
						}
						return
					}
				}
			case http.MethodPut:
				{
					if len(urlSplit) != 1 {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusBadRequest)
						if err := json.NewEncoder(w).Encode(map[string]string{"error": "unknown request"}); err != nil {
							return
						}
						return
					}
					data := make(map[string]any)
					if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
						mesErr(w, err, http.StatusBadRequest)
						return
					}
					record := make([]any, 0, len(tablesMap[urlSplit[0]].fields)-1)
					fieldsNames := make([]string, 0, len(tablesMap[urlSplit[0]].fields)-1)
					placeHolders := make([]string, 0, len(tablesMap[urlSplit[0]].fields)-1)
					for _, field := range tablesMap[urlSplit[0]].fields {
						if field.Extra == "auto_increment" {
							continue
						}
						if value, ok := data[field.Field]; ok {
							validValue, err := validateValue(field, value)
							if err != nil {
								mesErr(w, err, http.StatusBadRequest)
								return
							}
							record = append(record, validValue)
							fieldsNames = append(fieldsNames, fmt.Sprintf("`%s`", strings.ReplaceAll(field.Field, "`", "``")))
							placeHolders = append(placeHolders, "?")
						} else {
							if !field.Default.Valid {
								if field.Null == "YES" {
									record = append(record, nil)
									fieldsNames = append(fieldsNames, fmt.Sprintf("`%s`", strings.ReplaceAll(field.Field, "`", "``")))
									placeHolders = append(placeHolders, "?")
								} else {
									var value any
									switch {
									case strings.Contains(field.Type, "varchar") || strings.Contains(field.Type, "text"):
										{
											value = ""
										}
									case strings.Contains(field.Type, "float") || strings.Contains(field.Type, "double") || strings.Contains(field.Type, "decimal"):
										{
											value = float64(0)
										}
									case strings.Contains(field.Type, "int"):
										{
											value = int(0)
										}
									default:
										mesErr(w, fmt.Errorf("field %s have invalid type", field.Field), http.StatusBadRequest)
										return
									}
									record = append(record, value)
									fieldsNames = append(fieldsNames, fmt.Sprintf("`%s`", strings.ReplaceAll(field.Field, "`", "``")))
									placeHolders = append(placeHolders, "?")
								}
							}
						}
					}
					query := fmt.Sprintf("INSERT INTO `%s` (%s) VALUES (%s)", strings.ReplaceAll(urlSplit[0], "`", "``"), strings.Join(fieldsNames, ", "), strings.Join(placeHolders, ","))
					result, err := db.Exec(query, record...)
					if err != nil {
						mesErr(w, err, http.StatusInternalServerError)
						return
					}
					id, err := result.LastInsertId()
					if err != nil {
						mesErr(w, err, http.StatusInternalServerError)
						return
					}
					payload := map[string]any{
						"response": map[string]any{
							tablesMap[urlSplit[0]].keyfield: id,
						},
					}
					w.Header().Set("Content-Type", "application/json")
					if err := json.NewEncoder(w).Encode(payload); err != nil {
						return
					}
					return

				}
			case http.MethodPost:
				{
					if len(urlSplit) != 2 {
						mesErr(w, fmt.Errorf("unknown request"), http.StatusBadRequest)
						return
					} else {
						id, err := strconv.Atoi(urlSplit[1])
						if err != nil || id < 0 {
							mesErr(w, fmt.Errorf("invalid id"), http.StatusBadRequest)
							return
						}
						data := make(map[string]any)
						if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
							mesErr(w, err, http.StatusBadRequest)
							return
						}
						record := make([]any, 0, len(tablesMap[urlSplit[0]].fields)-1)
						fieldsNames := make([]string, 0, len(tablesMap[urlSplit[0]].fields)-1)
						for _, field := range tablesMap[urlSplit[0]].fields {
							if value, ok := data[field.Field]; ok {
								if field.Key == "PRI" {
									mesErr(w, fmt.Errorf("field %s have invalid type", field.Field), http.StatusBadRequest)
									return
								}
								validValue, err := validateValue(field, value)
								if err != nil {
									mesErr(w, err, http.StatusBadRequest)
									return
								}
								record = append(record, validValue)
								fieldsNames = append(fieldsNames, field.Field)
							}
						}
						if len(record) == 0 {
							payload := map[string]any{
								"response": map[string]any{
									"updated": 0,
								},
							}
							w.Header().Set("Content-Type", "application/json")
							if err := json.NewEncoder(w).Encode(payload); err != nil {
								return
							}
							return
						}
						query := fmt.Sprintf("UPDATE `%s` SET ", strings.ReplaceAll(urlSplit[0], "`", "``"))
						for id, fieldName := range fieldsNames {
							query += fmt.Sprintf("`%s` = ?", strings.ReplaceAll(fieldName, "`", "``"))
							if id != len(fieldsNames)-1 {
								query += ", "
							}
						}
						query += fmt.Sprintf(" WHERE `%s` = ?", strings.ReplaceAll(tablesMap[urlSplit[0]].keyfield, "`", "``"))
						record = append(record, id)
						result, err := db.Exec(query, record...)
						if err != nil {
							mesErr(w, err, http.StatusInternalServerError)
							return
						}
						affectedRows, err := result.RowsAffected()
						if err != nil {
							mesErr(w, err, http.StatusInternalServerError)
							return
						}
						payload := map[string]any{
							"response": map[string]any{
								"updated": affectedRows,
							},
						}
						w.Header().Set("Content-Type", "application/json")
						if err := json.NewEncoder(w).Encode(payload); err != nil {
							return
						}
						return
					}
				}
			case http.MethodDelete:
				{
					if len(urlSplit) != 2 {
						mesErr(w, fmt.Errorf("unknown request"), http.StatusBadRequest)
						return
					} else {
						id, err := strconv.Atoi(urlSplit[1])
						if err != nil || id < 0 {
							mesErr(w, fmt.Errorf("invalid id"), http.StatusBadRequest)
							return
						}
						result, err := db.Exec(fmt.Sprintf("DELETE FROM `%s` WHERE `%s` = ?", strings.ReplaceAll(urlSplit[0], "`", "``"), strings.ReplaceAll(tablesMap[urlSplit[0]].keyfield, "`", "``")), id)
						if err != nil {
							mesErr(w, err, http.StatusInternalServerError)
							return
						}
						updatedRows, err := result.RowsAffected()
						if err != nil {
							mesErr(w, err, http.StatusInternalServerError)
							return
						}
						payload := map[string]any{
							"response": map[string]any{
								"deleted": updatedRows,
							},
						}
						w.Header().Set("Content-Type", "application/json")
						if err := json.NewEncoder(w).Encode(payload); err != nil {
							return
						}
						return
					}
				}
			}
		} else {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			if err := json.NewEncoder(w).Encode(map[string]string{"error": "unknown table"}); err != nil {
				return
			}
			return
		}

	})

	return handler, nil
}

func mesErr(w http.ResponseWriter, err error, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(map[string]string{"error": err.Error()}); err != nil {
		return
	}
}

func readRecord(rows *sql.Rows, fields []*column) (map[string]any, error) {

	values := make([]any, len(fields))
	dest := make([]any, len(fields))
	for i := 0; i < len(fields); i++ {
		dest[i] = &values[i]
	}
	err := rows.Scan(dest...)
	if err != nil {
		return nil, err
	}
	record := make(map[string]any)
	for colId := range fields {
		rawBytes, ok := values[colId].([]byte)
		if !ok {
			record[fields[colId].Field] = values[colId]
		} else {
			record[fields[colId].Field] = string(rawBytes)
		}
	}
	return record, nil
}

func validateValue(field *column, value any) (any, error) {
	if value == nil {
		if field.Null == "YES" {
			return value, nil
		} else {
			return nil, fmt.Errorf("field %s have invalid type", field.Field)
		}
	} else {
		switch {
		case strings.Contains(field.Type, "varchar") || strings.Contains(field.Type, "text"):
			{
				if text, ok := value.(string); ok {
					return text, nil
				} else {
					return nil, fmt.Errorf("field %s have invalid type", field.Field)
				}
			}
		case strings.Contains(field.Type, "float") || strings.Contains(field.Type, "double") || strings.Contains(field.Type, "decimal"):
			{
				if num, ok := value.(float64); ok {
					return num, nil
				} else {
					return nil, fmt.Errorf("field %s have invalid type", field.Field)
				}
			}
		case strings.Contains(field.Type, "int"):
			{
				if num, ok := value.(float64); ok {
					if math.Trunc(num) == num {
						return num, nil
					} else {
						return nil, fmt.Errorf("field %s have invalid type", field.Field)
					}
				} else {
					return nil, fmt.Errorf("field %s have invalid type", field.Field)
				}
			}
		default:
			{
				return nil, fmt.Errorf("field %s have invalid type", field.Field)
			}
		}
	}
}
