# Base

wsl -d Ubuntu-26.04

cd /mnt/d/CODE/search-dpi

# Test
python3 dpi_tuner.py diagnose --urls ./urls
python3 dpi_tuner.py search --ciadpi ./byedpi/ciadpi --urls ./urls --pre-config ./pre-config.txt
python3 dpi_tuner.py eval --ciadpi ./byedpi/ciadpi --urls ./urls -- --tlsrec 1+s

# strategy lang (win)
python3 dpi_tuner.py search --ciadpi .\byedpi-win\ciadpi.exe --urls .\urls --corpus .\byebyedpi-config.txt --corpus-budget 400

# strategy lang (wsl/linux)
python3 dpi_tuner.py search --ciadpi ./byedpi/ciadpi --urls ./urls --corpus ./byebyedpi-config.txt --corpus-budget 400

# strategy lang (android) 
python3 dpi_tuner.py search --ciadpi .\byedpi-arc\ciadpi-aarch64 --urls .\urls --corpus .\byebyedpi-config.txt --corpus-budget 10