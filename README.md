# Show Sql

# Description
showsql is a utility that analyzes Go code, extracts SQL queries built with github.com/Masterminds/squirrel, and prints them to stdout.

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
- `squirrel.StatementBuilderType` fields get `squirrel.StatementBuilder` with the placeholder format found in the package sources (for example, `PlaceholderFormat(sq.Dollar)` in a constructor); if none is found, the default `?` placeholder is used.

Pointers to third-party structs (`*sql.DB`, `*zap.Logger`, `*pgxpool.Pool` and so on), unexported fields of structs from other packages, slices, maps and channels keep zero values, so calling methods on them before the database call still panics. Constructors are not called.
_______________________________________________________________________________________________

Database calls are detected automatically by their arguments, whatever the method is called, so in most cases no config is needed. A call is a database call if one of its arguments is:
- a `Sqlizer`, i.e. a value with a `ToSql` method, for example a squirrel builder: `r.db.Getx(ctx, &dst, query)`;
- a string variable assigned from `ToSql()`: `sql, args, err := query.ToSql()` and then `r.db.Exec(ctx, sql, args...)`.

The position of the argument does not matter, and the context is not required (`r.db.Exec(sql, args...)` works too). For a string query, the query arguments are the variable assigned from the same `ToSql()` call (`args` above), wherever it is passed: `r.db.Run(ctx, sql, args, WithRetry(3))` and `r.db.Run(ctx, args, sql)` print the right arguments. If it is not passed (the arguments are passed one by one), everything after the query is treated as the query arguments. To skip helpers and loggers, the called function or method must return an `error` as its last result and must not be declared in squirrel or in the standard library (except `database/sql`). Functions and methods of your package (wrappers) are not treated as database calls: they are executed, and the database call inside them is detected. Methods of interfaces declared in your package are database calls.

An early `return` is inserted before each database call, since no database connection is initialized (see below for calls on stubs).

If a call is not detected automatically, for example the query is passed as a string literal or is built without `ToSql`, it is found by the method name. A string literal that starts with an SQL keyword (`SELECT`, `INSERT`, `UPDATE`, `DELETE`, `WITH` and so on) is taken as the query wherever it is passed; otherwise the position of the query is given by the group of the method below. By default, these names are known: `Get`, `Getx`, `Select`, `Selectx`, `Exec`, `Execx`, `Query`, `Queryx`, `QueryRow`, `QueryxRow`. Other names can be listed in the `showsql.yaml` config file; they are added to the default ones. A call found by name is skipped if its query argument is not a string (or not a `Sqlizer` for the `execx` and `getx` groups), and calls of squirrel builder methods (for example, `psql.Select("id", "name", "email")`) are never treated as database calls. By default, the file is expected at `scripts/showsql.yaml`. You can specify a different path with the `-f={path to file}` flag.

Example config file:
```
exec:
- ExecContext
- QueryContext
- QueryRowContext
get:
- GetContext
- SelectContext
execx:
- ExecxContext
- QueryxContext
- QueryxRowContext
getx:
- GetxContext
- SelectxContext
```

The `exec` group is for methods with the arguments `(ctx context.Context, query string, args ...interface{})`  
The `get` group is for methods with the arguments `(ctx context.Context, dest interface{}, query string, args ...interface{})`  
The `execx` group is for methods with the arguments `(ctx context.Context, sq Sqlizer)`  
The `getx` group is for methods with the arguments `(ctx context.Context, dest interface{}, sqlizer Sqlizer)`  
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
-f=string, path to the config file listing the database call methods  

# Limitations
The utility runs your code with generated input, so it cannot handle every case. Known limitations:

- Methods of generic types (`func (r *Repo[T]) Get(...)`) are not supported.
- Only methods can be passed with `-m`; plain functions cannot (database calls inside them are printed when the method calls them).
- Unexported methods are not shown in the navigation interface, but they can be passed with `-m`.
- Constructors are not called. Fields are populated by the rules described above, so pointers to third-party structs (`*sql.DB`, `*zap.Logger` and so on), unexported fields of structs from other packages, slices, maps and channels keep zero values; calling methods on them before the database call panics.
- If the database is a concrete type (for example, `*sqlx.DB` or `*pgxpool.Pool`) and not an interface, only the first query of the method is printed.
- Interfaces with unexported methods from another package (for example, `testing.TB`), or with types from internal packages of other modules, cannot be stubbed; `nil` is passed instead.
- Stubs do nothing and return fixed values, so code that checks for `nil`, uses type assertions to concrete types or depends on the returned data may take a different branch than in production. Only the queries on the executed branch are printed.
- Automatic detection needs the package to compile (it uses type information). Calls whose query is neither a `Sqlizer` nor a variable assigned from `ToSql()` are found only by the method name, and for them the position of the query argument is fixed for each group of the config file.
- A wrapper declared in your package in another file than the method is executed as is: the database call inside it is not printed (and panics if the database is not a stub).
- Code is inserted line by line before the database call, so a database call inside a multi-line expression, or two database calls on the same line, may not be handled.
- The package is copied into `cmd/showsql_tmp` and compiled as `package main`: `init` functions of the package are executed, and `//go:embed` directives with relative paths do not work.
- The utility must be run from the module root (the directory with `go.mod`), and the Go toolchain must be installed.

# AI assistance
The idea of the utility and its original implementation are mine. Later I developed it together with Claude.

- generating stubs for interfaces passed as method arguments and populating the fields of the repository struct (using `go/packages` and `go/types`);
- end-to-end golden tests and unit tests, the Makefile, the CI workflow and the linter config.
