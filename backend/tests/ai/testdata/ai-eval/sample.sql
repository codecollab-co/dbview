-- Sample shop database for the text-to-SQL eval (SQLite). Deterministic: no random data at run time.
CREATE TABLE customers (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  email TEXT NOT NULL UNIQUE,
  country TEXT NOT NULL,
  signup_date TEXT NOT NULL  -- YYYY-MM-DD
);
CREATE TABLE products (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  category TEXT NOT NULL,
  price REAL NOT NULL,
  stock INTEGER NOT NULL
);
CREATE TABLE orders (
  id INTEGER PRIMARY KEY,
  customer_id INTEGER NOT NULL REFERENCES customers(id),
  order_date TEXT NOT NULL,  -- YYYY-MM-DD
  status TEXT NOT NULL CHECK (status IN ('pending','paid','shipped','cancelled')),
  total REAL NOT NULL
);
CREATE TABLE order_items (
  id INTEGER PRIMARY KEY,
  order_id INTEGER NOT NULL REFERENCES orders(id),
  product_id INTEGER NOT NULL REFERENCES products(id),
  quantity INTEGER NOT NULL,
  unit_price REAL NOT NULL
);
CREATE TABLE reviews (
  id INTEGER PRIMARY KEY,
  product_id INTEGER NOT NULL REFERENCES products(id),
  customer_id INTEGER NOT NULL REFERENCES customers(id),
  rating INTEGER NOT NULL CHECK (rating BETWEEN 1 AND 5),
  created_at TEXT NOT NULL
);

INSERT INTO customers VALUES (1,'Asha Rao','asha.rao@example.test','IN','2023-02-04');
INSERT INTO customers VALUES (2,'Ben Carter','ben.carter@example.test','FR','2023-03-07');
INSERT INTO customers VALUES (3,'Chloe Dubois','chloe.dubois@example.test','DE','2023-04-10');
INSERT INTO customers VALUES (4,'Dmitri Ivanov','dmitri.ivanov@example.test','UK','2023-05-13');
INSERT INTO customers VALUES (5,'Elena Rossi','elena.rossi@example.test','US','2023-06-16');
INSERT INTO customers VALUES (6,'Farid Khan','farid.khan@example.test','IN','2023-07-19');
INSERT INTO customers VALUES (7,'Grace Lee','grace.lee@example.test','FR','2023-08-22');
INSERT INTO customers VALUES (8,'Hans Muller','hans.muller@example.test','DE','2023-09-25');
INSERT INTO customers VALUES (9,'Isha Patel','isha.patel@example.test','UK','2023-10-01');
INSERT INTO customers VALUES (10,'Jack Smith','jack.smith@example.test','US','2023-11-04');
INSERT INTO customers VALUES (11,'Kavya Nair','kavya.nair@example.test','IN','2023-12-07');
INSERT INTO customers VALUES (12,'Liam Walsh','liam.walsh@example.test','FR','2023-01-10');
INSERT INTO products VALUES (1,'Atlas of Rivers','books',24.50,40);
INSERT INTO products VALUES (2,'Wooden Train','toys',18.00,15);
INSERT INTO products VALUES (3,'Claw Hammer','tools',12.75,60);
INSERT INTO products VALUES (4,'Garden Hose','garden',22.00,0);
INSERT INTO products VALUES (5,'Chess Set','toys',30.00,22);
INSERT INTO products VALUES (6,'Cookbook Basics','books',15.50,35);
INSERT INTO products VALUES (7,'Cordless Drill','tools',89.99,8);
INSERT INTO products VALUES (8,'Plant Pot','garden',8.25,120);
INSERT INTO products VALUES (9,'Puzzle 1000','toys',16.00,0);
INSERT INTO products VALUES (10,'Sci-Fi Omnibus','books',27.50,18);
INSERT INTO orders VALUES (1,7,'2024-02-06','paid',93.50);
INSERT INTO orders VALUES (2,4,'2024-03-11','shipped',143.00);
INSERT INTO orders VALUES (3,7,'2024-04-16','paid',54.00);
INSERT INTO orders VALUES (4,6,'2024-05-21','paid',277.98);
INSERT INTO orders VALUES (5,5,'2024-06-26','paid',245.98);
INSERT INTO orders VALUES (6,5,'2024-07-04','paid',82.50);
INSERT INTO orders VALUES (7,2,'2024-08-09','paid',51.00);
INSERT INTO orders VALUES (8,3,'2024-09-14','pending',8.25);
INSERT INTO orders VALUES (9,3,'2024-10-19','paid',46.50);
INSERT INTO orders VALUES (10,4,'2024-11-24','pending',123.50);
INSERT INTO orders VALUES (11,10,'2024-12-02','shipped',122.75);
INSERT INTO orders VALUES (12,2,'2024-01-07','cancelled',98.00);
INSERT INTO orders VALUES (13,7,'2024-02-12','shipped',135.50);
INSERT INTO orders VALUES (14,3,'2024-03-17','paid',69.50);
INSERT INTO orders VALUES (15,1,'2024-04-22','cancelled',22.00);
INSERT INTO orders VALUES (16,8,'2024-05-27','shipped',309.98);
INSERT INTO orders VALUES (17,9,'2024-06-05','cancelled',233.98);
INSERT INTO orders VALUES (18,1,'2024-07-10','paid',42.75);
INSERT INTO orders VALUES (19,5,'2024-08-15','paid',52.25);
INSERT INTO orders VALUES (20,4,'2024-09-20','shipped',49.00);
INSERT INTO orders VALUES (21,6,'2024-10-25','paid',98.00);
INSERT INTO orders VALUES (22,6,'2024-11-03','cancelled',183.50);
INSERT INTO orders VALUES (23,5,'2024-12-08','pending',46.50);
INSERT INTO orders VALUES (24,10,'2024-01-13','paid',243.50);
INSERT INTO orders VALUES (25,5,'2024-02-18','cancelled',142.00);
INSERT INTO orders VALUES (26,7,'2024-03-23','shipped',27.50);
INSERT INTO orders VALUES (27,2,'2024-04-01','paid',130.00);
INSERT INTO orders VALUES (28,7,'2024-05-06','cancelled',100.50);
INSERT INTO orders VALUES (29,6,'2024-06-11','paid',505.46);
INSERT INTO orders VALUES (30,9,'2024-07-16','pending',22.00);
INSERT INTO order_items VALUES (1,1,4,3,22.00);
INSERT INTO order_items VALUES (2,1,10,1,27.50);
INSERT INTO order_items VALUES (3,2,5,2,30.00);
INSERT INTO order_items VALUES (4,2,3,4,12.75);
INSERT INTO order_items VALUES (5,2,9,2,16.00);
INSERT INTO order_items VALUES (6,3,2,3,18.00);
INSERT INTO order_items VALUES (7,4,1,4,24.50);
INSERT INTO order_items VALUES (8,4,7,2,89.99);
INSERT INTO order_items VALUES (9,5,4,3,22.00);
INSERT INTO order_items VALUES (10,5,7,2,89.99);
INSERT INTO order_items VALUES (11,6,10,3,27.50);
INSERT INTO order_items VALUES (12,7,3,4,12.75);
INSERT INTO order_items VALUES (13,8,8,1,8.25);
INSERT INTO order_items VALUES (14,9,6,3,15.50);
INSERT INTO order_items VALUES (15,10,1,4,24.50);
INSERT INTO order_items VALUES (16,10,3,2,12.75);
INSERT INTO order_items VALUES (17,11,1,4,24.50);
INSERT INTO order_items VALUES (18,11,8,3,8.25);
INSERT INTO order_items VALUES (19,12,1,4,24.50);
INSERT INTO order_items VALUES (20,13,6,1,15.50);
INSERT INTO order_items VALUES (21,13,5,4,30.00);
INSERT INTO order_items VALUES (22,14,6,1,15.50);
INSERT INTO order_items VALUES (23,14,2,3,18.00);
INSERT INTO order_items VALUES (24,15,4,1,22.00);
INSERT INTO order_items VALUES (25,16,7,2,89.99);
INSERT INTO order_items VALUES (26,16,1,4,24.50);
INSERT INTO order_items VALUES (27,16,9,2,16.00);
INSERT INTO order_items VALUES (28,17,2,3,18.00);
INSERT INTO order_items VALUES (29,17,7,2,89.99);
INSERT INTO order_items VALUES (30,18,8,3,8.25);
INSERT INTO order_items VALUES (31,18,2,1,18.00);
INSERT INTO order_items VALUES (32,19,8,3,8.25);
INSERT INTO order_items VALUES (33,19,10,1,27.50);
INSERT INTO order_items VALUES (34,20,1,2,24.50);
INSERT INTO order_items VALUES (35,21,1,4,24.50);
INSERT INTO order_items VALUES (36,22,5,2,30.00);
INSERT INTO order_items VALUES (37,22,1,4,24.50);
INSERT INTO order_items VALUES (38,22,3,2,12.75);
INSERT INTO order_items VALUES (39,23,6,3,15.50);
INSERT INTO order_items VALUES (40,24,1,4,24.50);
INSERT INTO order_items VALUES (41,24,3,2,12.75);
INSERT INTO order_items VALUES (42,24,5,4,30.00);
INSERT INTO order_items VALUES (43,25,4,1,22.00);
INSERT INTO order_items VALUES (44,25,5,4,30.00);
INSERT INTO order_items VALUES (45,26,10,1,27.50);
INSERT INTO order_items VALUES (46,27,9,2,16.00);
INSERT INTO order_items VALUES (47,27,1,4,24.50);
INSERT INTO order_items VALUES (48,28,2,1,18.00);
INSERT INTO order_items VALUES (49,28,10,3,27.50);
INSERT INTO order_items VALUES (50,29,5,4,30.00);
INSERT INTO order_items VALUES (51,29,3,2,12.75);
INSERT INTO order_items VALUES (52,29,7,4,89.99);
INSERT INTO order_items VALUES (53,30,4,1,22.00);
INSERT INTO reviews VALUES (1,6,1,4,'2024-02-03');
INSERT INTO reviews VALUES (2,7,10,2,'2024-03-05');
INSERT INTO reviews VALUES (3,8,1,1,'2024-04-07');
INSERT INTO reviews VALUES (4,9,6,5,'2024-05-09');
INSERT INTO reviews VALUES (5,10,1,4,'2024-06-11');
INSERT INTO reviews VALUES (6,9,4,2,'2024-07-13');
INSERT INTO reviews VALUES (7,10,3,2,'2024-08-15');
INSERT INTO reviews VALUES (8,1,6,2,'2024-09-17');
INSERT INTO reviews VALUES (9,10,1,4,'2024-10-19');
INSERT INTO reviews VALUES (10,7,10,1,'2024-11-21');
INSERT INTO reviews VALUES (11,6,1,3,'2024-12-23');
INSERT INTO reviews VALUES (12,9,4,3,'2024-01-25');
INSERT INTO reviews VALUES (13,4,9,2,'2024-02-27');
INSERT INTO reviews VALUES (14,7,10,2,'2024-03-02');
INSERT INTO reviews VALUES (15,6,7,5,'2024-04-04');
INSERT INTO reviews VALUES (16,7,8,4,'2024-05-06');
INSERT INTO reviews VALUES (17,10,7,5,'2024-06-08');
INSERT INTO reviews VALUES (18,7,10,4,'2024-07-10');
