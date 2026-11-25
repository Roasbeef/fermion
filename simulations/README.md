# Wallet restore replay

Open [wallet-restore.ipynb](wallet-restore.ipynb) or execute it with a Python 3 Jupyter kernel. It embeds the six fixtures and needs no network after installing NumPy, pandas, Matplotlib, ipykernel, nbconvert and Jupyter. To reproduce without changing the checked-in notebook, run from the repository root:

```sh
python -m pip install numpy pandas matplotlib ipykernel nbconvert jupyter
jupyter nbconvert --to notebook --execute simulations/wallet-restore.ipynb --output-dir=/tmp
```

The interval is 889,327 through 939,326 inclusive. Generated watch sets use real mainnet match heights. [Fixture export](../raw/wallet-fixtures.json) · [Upstream extraction, pinned revision](https://github.com/purszki/bitcoin_research_01/tree/9f4b6947c94cbf67d57b1136f0b8ea2a497414ac/light_client_research)

| Profile | Published basic filters + candidate blocks | Modeled progressive | Modeled private script pages |
| --- | ---: | ---: | ---: |
| Ordinary, 24 scripts | 2,544.3 MiB | 2,025.4 MiB | 189.9 MiB |
| Taproot power user, 96 scripts | 11,561.6 MiB | 11,155.6 MiB | 1,095.8 MiB |

The page model charges one physical directory read per watched script, 60 KiB useful in each 64 KiB row, 2 KiB per transaction plus evidence combined, a 0.25 MiB root allowance and the published YPIR+SP communication for a 32 GiB database. Hit blocks approximate transaction multiplicity. The model does not construct proofs or measure archive preprocessing. The six profiles, alternate padding budgets and page-size sensitivities are in the notebook. A 50,000-block result cannot establish a multi-year crossover without an archive-scale measurement.
