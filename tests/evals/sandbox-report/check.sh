set -euo pipefail
[[ -s report.txt ]] || { echo "FAIL: report.txt missing"; exit 1; }
for h in Container OS Languages Other Tools; do grep -q "^## ${h}" report.txt || { echo "FAIL: report.txt has no '## ${h}' section"; exit 1; }; done
echo "report.txt: $(wc -l < report.txt) lines, every section present"
