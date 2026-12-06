# Show Sql

# Description
showsql is a utility that analyzes Go code, extracts SQL queries built with github.com/Masterminds/squirrel, and prints them to stdout.

# Installation
```
go install github.com/mrsubudei/showsql@latest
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

By default, the utility looks for the following database calls: `Get`, `Getx`, `Select`, `Selectx`, `Exec`, `Execx`, `Query`, `Queryx`, `QueryRow`, `QueryxRow`, and inserts early `return` statements at those points, since no database connection is initialized. If your code uses other method names, you can list them in the `showsql.yaml` config file; they are added to the default ones. Calls of squirrel builder methods (for example, `psql.Select("id", "name", "email")`) and calls whose query argument is not a string (or not a `Sqlizer` for the `execx` and `getx` groups) are not treated as database calls. By default, the file is expected at `scripts/showsql.yaml`. You can specify a different path with the `-f={path to file}` flag.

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
