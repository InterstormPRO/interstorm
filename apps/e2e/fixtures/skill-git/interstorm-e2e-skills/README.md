# interstorm-e2e-skills

A fixture repository for the end-to-end skill-catalog specs
(`apps/e2e/tests/skills/skill-git-import.spec.ts`). It is served by the
`mock-git` service in `deploy/docker-compose.e2e.yml`, which answers the
`/{host}/{owner}/{repo}/archive/{ref}.tar.gz` URLs a real Git host would,
so the import path runs for real without reaching the internet.

The skill lives below `skills/`, the way a monorepo keeps several skills
side by side; the spec imports it with `path: "skills/release-notes"`.
