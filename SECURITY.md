# Security

pubgate reads the workflow files inside the directory you point it at and
prints a report. It makes no network connections, does not run the commands it
finds in workflows, does not read `.env` files and does not write files other
than the output you redirect.

## Supported versions

Only the latest release of pubgate receives security fixes. Before 1.0, that is
the newest 0.x release.

## Reporting a vulnerability

Please report vulnerabilities privately:

- GitHub private vulnerability reporting on this repository (Security tab,
  "Report a vulnerability"), or
- email to info@uc.surf

Include the version, the command you ran, and a minimal workflow file or
repository layout that shows the problem. Do not open a public issue for an
unfixed vulnerability.

We acknowledge reports within 3 business days and aim to share an assessment
within 10 days.

Things that count: reading a file outside the directory you named, executing
anything from a workflow file, opening a network connection, or unbounded
memory or time on a hostile workflow file.

Things that do not count: a workflow that passes the checks but is still
unsafe. The checks read the workflow text and the README lists what they cannot
see.
