#!/usr/bin/env python3
import csv
p = '<home>/v2-ten-rounds/line-combos/combinations.csv'
out = '<home>/v2-ten-rounds/line-combos/evidence/csv-rows-check.txt'
r = list(csv.reader(open(p, encoding='utf-8')))
with open(out, 'w', encoding='utf-8') as f:
    for row in r:
        f.write(' | '.join(row) + '\n')
print('wrote', out)
