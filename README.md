# Show Sql

# Description
showsql is a utility that analyzes Go code, extracts SQL queries built with github.com/Masterminds/squirrel, and prints them to stdout.

When a query is built with a squirrel builder, it is often hard to tell from the code what SQL it produces: conditions are added in branches, columns come from constants, and so on. Calling `ToSql()` and printing the result is not always simple either: the code may run asynchronously, in a cron job, or only in specific cases. showsql runs the method you choose with generated arguments and prints the queries it builds, without changing your code and without a database.

![showsql demo](docs/demo.gif)

# Installation
```
go install github.com/mrsubudei/showsql/cmd/showsql@latest
```

# Usage
The utility must be run from the project's root directory.
```
showsql [OPTION]...
```

After launch, a navigation interface opens:

1. Use the ↑ / ↓ keys to move through directories.
2. Press Enter to select the file containing the queries.
3. Select the method name.

Alternatively, run it with the -p={path to file} and -m={method name} flags:
```
showsql -p=internal/repo/users/store.go -m=GetByID [OPTION]...
```

If several types in the file have a method with the same name, specify the type: `-m=UserRepo.GetByID`. In the navigation interface such methods are shown as `Type.Method`.

# How it works
The utility copies the files containing the queries into a temporary directory, `cmd/showsql_tmp`, generates a `main.go` entry point and a `showsql_stubs.go` file with interface stubs, runs it, and then deletes the temporary directory. To keep the temporary directory, run with the `-k` flag.
_______________________________________________________________________________________________
Only methods can be called; plain functions are not shown and cannot be passed with `-m`, but database calls inside plain functions are printed when the method calls them. Methods of generic types (`func (r *Repo[T]) ...`) are not supported.
_______________________________________________________________________________________________
The fields of the repository struct are populated before the method is called, so the code can call methods on them (for example, `s.someField.SomeMethod`) before the database call:
- interface fields (declared in your project, in the standard library or in a third-party library) get generated stubs, see below;
- function fields get functions that call their callback arguments and return populated values;
- structs and pointers to structs declared in your module, and anonymous structs, are populated recursively (up to 5 levels deep);
- string, numeric, boolean and `time.Duration` fields are populated like method arguments;
- `squirrel.StatementBuilderType` fields get `squirrel.StatementBuilder` with the placeholder format found in the package sources (for example, `PlaceholderFormat(sq.Dollar)` in a constructor) or, if there is none, in the package that declares the field (for example, `Builder` of an embedded `*postgres.Postgres` set in `postgres.New`); if none is found, the default `?` placeholder is used.

Pointers to third-party structs (`*sql.DB`, `*zap.Logger`, `*pgxpool.Pool` and so on), unexported fields of structs from other packages, slices, maps and channels keep zero values, so calling methods on them before the database call still panics. Constructors are not called.
_______________________________________________________________________________________________

A database call is any call that gets a squirrel builder or the result of its `ToSql()`, whatever the method is called:
- a builder (any `Sqlizer`, i.e. a value with a `ToSql` method): `r.db.Getx(ctx, &dst, query)`;
- the query string from `ToSql()` and its arguments: `sql, args, err := query.ToSql()`, then `r.db.Exec(ctx, sql, args...)`.
- a builder that runs the query itself with the runner set by `RunWith`: `query.RunWith(db).QueryContext(ctx)`, `query.QueryRowContext(ctx).Scan(&name)`, `query.Exec()`, and the `sq.ExecWith`, `sq.QueryContextWith`, `sq.QueryRowContextWith` functions and so on.

The order of the arguments does not matter: the context, `dest`, labels and options can go anywhere, and the context is not required. Calls of squirrel builder methods (`psql.Select("id", "name")`), standard library functions (except `database/sql`) and functions that return neither an `error` as the last result nor a row with a `Scan` method (`QueryRow` of pgx and `database/sql`) are not treated as database calls. Wrappers declared in your package (in any of its files) are executed, and the database call inside them is printed: for example, `r.get(ctx, &dst, query)` declared in `store.go` and called from `users.go`.

A query in a string literal or a constant is supported only in a fixed position: as the first argument, or the first after the context, followed by the query arguments: `r.db.Exec(ctx, "UPDATE users SET name = ? WHERE id = ?", name, id)`. The literal must start with an SQL keyword (`SELECT`, `INSERT`, `UPDATE`, `DELETE`, `WITH` and so on).

| Query argument | Detected |
|---|---|
| `r.db.Exec(ctx, "UPDATE ...", id)`, `r.db.Exec("UPDATE ...", id)` | yes |
| a constant: `const q = "UPDATE ..."`, then `r.db.Exec(ctx, q, id)` | yes |
| a literal in another position: `r.db.Select(ctx, &dst, "SELECT ...", id)` | no |
| a string variable, field or parameter: `r.db.Exec(ctx, r.query, id)` | no |
| a built string: `fmt.Sprintf(...)`, `q + " FOR UPDATE"` | no |

An early `return` is inserted before each database call, since no database connection is initialized (see below for calls on stubs).
_______________________________________________________________________________________________
If a method contains two or more database calls, all queries are printed in the order they are executed, provided the database is a field or argument of an interface type: it gets a stub, so each call is executed and does nothing. If the database is a concrete type (for example, `*sqlx.DB` or `*pgxpool.Pool`), an early `return` is made after the first query is printed, so only the first query is shown.
_______________________________________________________________________________________________

Before the method containing the query is called, all input arguments are filled with values. Composite types, including structs, are also filled recursively down to primitive types. Strings are filled with `str1`, `str2`, `str3`, and so on; numbers with prime numbers starting from 7, 11, 13, and so on; booleans are always `true`; time.Time values start at `2025-01-01` and increase by 1 day each. To leave default (zero) values instead, use these flags: `-i` sets all numbers to 0, `-s` sets all strings to empty, `-b` sets all booleans to `false`, `-t` sets all time.Time values to `0001-01-01`.

By default, slices, arrays, and maps are filled with only one element. To increase the number of elements, use the `-n={number}` flag (maximum 10).
_______________________________________________________________________________________________

`context.Context` arguments are filled with `context.Background()`.

For other interface arguments (and interface fields of the repository struct), stubs are generated: the utility loads the package with full type information, finds the interface wherever it is declared (your project, the standard library or a third-party library), and generates a type implementing every interface method. Stub methods:
- return `nil` for `error`, `false` for `bool` (so branches like `if found := cache.Get(...); found { return }` are not taken), `context.Background()` for `context.Context`, a stub for other interfaces (so `tx, _ := tm.Begin(ctx); tx.Commit(ctx)` works), and populated values for everything else;
- call their function arguments, so code inside callbacks is executed, for example a query built inside a transaction wrapper `tm.WithTx(ctx, func(ctx context.Context, tx Tx) error {...})`.

An interface cannot be stubbed if it has unexported methods from another package (for example, `testing.TB`) or uses types that cannot be imported (internal packages of other modules). In this case `nil` is passed.

# Options
-v, version  
-h, help  
-p=string, path to the file  
-m=string, method name (or Type.Method)  
-k, do not delete the temporary directory  
-i, fill all numeric arguments with the default value  
-s, fill all string arguments with the default value  
-b, fill all boolean arguments with the default value  
-t, fill all time.Time arguments with the default value  
-n=int, number of elements in filled slices, arrays, and maps (maximum 10)  

# Limitations
The utility runs your code with generated input, so it cannot handle every case. Known limitations:

- Methods of generic types (`func (r *Repo[T]) Get(...)`) are not supported.
- Only methods can be passed with `-m`; plain functions cannot (database calls inside them are printed when the method calls them).
- Unexported methods are not shown in the navigation interface, but they can be passed with `-m`.
- Constructors are not called. Fields are populated by the rules described above, so pointers to third-party structs (`*sql.DB`, `*zap.Logger` and so on), unexported fields of structs from other packages, slices, maps and channels keep zero values; calling methods on them before the database call panics.
- If the database is a concrete type (for example, `*sqlx.DB` or `*pgxpool.Pool`) and not an interface, only the first query of the method is printed.
- Interfaces with unexported methods from another package (for example, `testing.TB`), or with types from internal packages of other modules, cannot be stubbed; `nil` is passed instead.
- Stubs do nothing and return fixed values, so code that checks for `nil`, uses type assertions to concrete types or depends on the returned data may take a different branch than in production. Only the queries on the executed branch are printed.
- The package must compile: database calls are detected by the types of their arguments.
- The query must be passed as a builder or as the string variable from `ToSql()` itself. A string changed after `ToSql()` (`sql + " FOR UPDATE"`, `fmt.Sprintf(...)`, a type conversion), a query received as a `string` parameter or returned by your own helper instead of `ToSql()` is not detected.
- A query in a string literal or a constant is detected only as the first argument or the first after the context, and only if it starts with an SQL keyword; everything after it is printed as the query arguments. A query in a string variable, a field or the result of `fmt.Sprintf` is not detected.
- Code is inserted line by line before the database call, so a database call inside a multi-line expression, or two database calls on the same line, may not be handled.
- The package is copied into `cmd/showsql_tmp` and compiled as `package main`: `init` functions of the package are executed, and `//go:embed` directives with relative paths do not work.
- The utility must be run from the module root (the directory with `go.mod`), and the Go toolchain must be installed.

# AI assistance
The idea of the utility and its original implementation are mine. Later I developed it together with Claude.

- detecting database calls automatically by their arguments (a squirrel builder or the result of `ToSql()` in any position), instead of method names from a config file;
- generating stubs for interfaces passed as method arguments and populating the fields of the repository struct (using `go/packages` and `go/types`);
- end-to-end golden tests and unit tests, the Makefile, the CI workflow and the linter config.
