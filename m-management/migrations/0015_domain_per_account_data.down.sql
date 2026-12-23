-- Written by hand. Moving domains to accounts (0015 up) cannot be undone from the data alone: the
-- domains it added and the zones it moved stay as they are. 0014 down then drops the columns, and
-- fails to restore the unique apex index while two accounts hold the same apex.
SELECT 1;
