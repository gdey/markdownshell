# Contributing

## Clean-room rule

goctave must not be a derivative work of GNU Octave.

- **Do not read, copy or translate Octave's C, C++ or Fortran sources**
  (`libinterp`, `liboctave`, including the `%!test` blocks embedded in those
  files) when working on this project.
- **Do not copy Octave's `.m` files** into this repository. They are GPL-3.
  Users may point goctave at their own copy at run time.
- Work from public documentation (the Octave manual, MATLAB function
  reference), textbooks and papers for algorithms, and black-box observation
  of a running Octave (`tools/oracle.sh`).
- Test scripts under `testdata/` must be written from scratch.

By opening a pull request you confirm your contribution follows this rule.

## Adding a built-in

1. Add the function to the matching family file in `builtin/`.
2. Check argument counts and classes; use Octave's error message wording.
3. Add a conformance script under `testdata/conformance/<area>/` with its
   `.golden`, and list it in `UNVERIFIED.txt` until checked with the oracle.

## Checks

```
go vet ./...
go test ./...
```

No dependencies beyond gonum (`gonum.org/v1/gonum`, used by `linalg`) without
discussion: everything else is standard library only.
