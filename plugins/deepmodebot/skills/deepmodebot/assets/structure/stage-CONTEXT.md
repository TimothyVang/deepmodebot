# {NN}_{stage-name} - {the job in five words}

One job: {the single thing this stage does}.

## Inputs
- Working (this run): `../{previous-stage}/output/{file}`
- Reference (every run): `../../_shared/{rules}.md`
- Reference (every run): `references/{guide}.md`

Do NOT load: {what an eager agent would wrongly pull in, such as earlier runs or the whole `_shared/` folder}.

## Process
1. If an input is missing or empty, stop and say which.
2. {The transformation, following the reference files. A step that is code names its command.}
3. {A hard limit, such as length, count or format.}

## Outputs
- `{artifact}.md` -> `output/`

## Check
{Who or what checks, as one concrete act: a person reads it aloud, a command must exit 0, or a small model answers one question. A check that isn't a person writes `output/check.md`, first line `pass` or `fail: <why>`.}
