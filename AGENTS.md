# pdf-flattener-go agent guide

Go library and command that flatten PDFs to a static page representation.

## Output contracts

These choices are deliberate and public; change them only with the user's word:

- JPX images are decoded (Decode applied) even though the PDF spec says to ignore JPX Decode
  in this context; the output keeps the image.
- Hidden layers are dropped; annotations and form fields are drawn into the page; output
  intents are kept.
- Damaged rows and files are accepted and parsing goes on behind them where possible.

## Optimisation

Do not declare optimisation complete while the user asked for proof of a limitation or a
performance bound; finish the requested measurement and show the evidence, or say plainly what
is still unproven.

