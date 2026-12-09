def walk(rows: list[list[int]]) -> int:
    total = 0
    for row in rows:
        for cell in row:
            if cell > 0:
                while cell > 10:
                    if cell % 2:
                        total += 1
                    cell -= 1
    return total
