#!/usr/bin/env python3
import csv
p = '<home>/v2-ten-rounds/line-combos/combinations.csv'
r = list(csv.reader(open(p, encoding='utf-8')))
print('rows', len(r), 'header', len(r[0]), 'bad', [i+1 for i, x in enumerate(r) if len(x) != 13][:10])
print('ids', r[1][0], r[-1][0])
