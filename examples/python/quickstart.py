from kenya_tax_compliance import KenyaTaxClient

client = KenyaTaxClient("http://127.0.0.1:8094")
print(client.suggest("exported coffee"))
print(client.calculate(522.00, tax_type="B", price_mode="inclusive"))
