SELECT l.id,l.name,lp.path
FROM library l JOIN library_path lp ON lp.library_id=l.id
WHERE %s ORDER BY l.id,lp.id
