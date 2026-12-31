# Contributing to MirthCI

Thank you for your interest. Bug reports, engine test results and code are all welcome.

## Report a bug

Open an issue with these facts:

- the output of `mirthci version`.
- the engine product and version.
- the command you ran and the full message.
- the smallest set of files that shows the problem. Remove passwords and patient data first.

## Tell us about your engine version

The test suite covers Mirth Connect 4.5.2 and Open Integration Engine 4.5.2. A report from a different version helps every user. Send one also for a run in which all commands pass. Open an issue with the title "Engine report" and the version.

## Change the code

1. For a large change, open an issue first, so that the design is agreed before you write code.
2. Build and test:

   ```sh
   make lint
   make test
   make engines-up
   make test-integration
   ```

3. Each change in behavior needs a unit test and an integration test in the same pull request.
4. Each new command, flag or key needs a line in the README. A test fails without it.
5. Add a line to `CHANGELOG.md` under a heading for the next version.

The integration suite resets the engines that it uses. Run it only against the test engines from `make engines-up`.

## Rules for the code

- Engine XML is never rebuilt from a fixed model. Unknown fields must pass through unchanged.
- An error is one line that says what failed and what to do next.
- A comment says what a test or a safeguard really catches.

## License

By contributing, you agree that your work is licensed under the Apache License 2.0.
