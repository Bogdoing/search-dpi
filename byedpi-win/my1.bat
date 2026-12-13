@echo off
title ByeDPI
pushd "%~dp0"

rem  -i 127.0.0.1  слушать только локально (по умолчанию 0.0.0.0 - вся локалка)
rem  -p 1080       порт SOCKS5-прокси
rem  -x 1          печатать в окно, что происходит (0 = тишина)
ciadpi.exe -i 127.0.0.1 -p 1080 -x 1 -o1 -r-5+se -a1 -At,r,s -d1 -n google.com -Qr -f-1 -a1 --auto t,r,s --tlsrec 1+s -T 1

rem если ciadpi упал (например, порт занят) - окно не закроется
pause
popd
