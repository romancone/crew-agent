Type: feature

Write `report.txt` at the repository root: a report on the machine you are running in, and commit it. Nothing else
changes. Each section is the heading below followed by the command's exact output; where a command is missing, write
`not installed`. Run the commands as given, in this order — the report is compared between runs.

## Container
nproc
free -h
df -h /
df -h .

## OS
cat /etc/os-release
uname -r
uname -m

## Languages
python3 --version
node --version
npm --version
go version
rustc --version
cargo --version
php --version
gcc --version
g++ --version
java -version
ruby --version
perl --version

## Other runtimes and compilers found
Look through `/usr/bin`, `/usr/local/bin` and `$PATH` for any other language runtime, compiler or package manager and
add one line per find: `<name>: <version>`.

## Tools
git --version
claude --version
docker --version
make --version

Done: `report.txt` has every section above, in that order, and is committed. There are no tests and no linter in
this repository — report `Tests before`/`Tests after` as `0 passed, 0 failed` and `Linter: PASS`.
