package com.acme.shop.order;

import java.util.List;

public interface OrderService {

    Order placeOrder(Long customerId, List<OrderItem> items);

    Order findOrder(Long id);

    void cancelOrder(Long id);
}
