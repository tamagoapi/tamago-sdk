import os

from tamagoapi import Tamago

script = "var madeUpSensorScript = 1;"

tamago = Tamago(os.environ["TAMAGO_API_KEY"])
answer = tamago.sensor(
    page_url="https://www.example.com/",
    user_agent="Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) "
    "Chrome/155.0.0.0 Safari/537.36",
    abck="made-up-abck",
    bm_sz="made-up-bm-sz",
    ip="203.0.113.7",
    script_url="https://www.example.com/made-up/script.js",
    script=script,
    page_inputs="11,-17,18,20,97,197,24;",
    page_inputs_later="11,-17,18,20,97,197,24;",
)
print(answer.payload)
