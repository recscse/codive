package com.acme.shop.order;

import com.acme.shop.common.NotFoundException;
import com.acme.shop.customer.Customer;
import com.acme.shop.customer.CustomerRepository;
import com.acme.shop.payment.PaymentClient;
import java.util.List;
import lombok.RequiredArgsConstructor;
import org.modelmapper.ModelMapper;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;

@Service
@RequiredArgsConstructor
public class OrderServiceImpl implements OrderService {

    private final OrderRepository orderRepository;
    private final CustomerRepository customerRepository;
    private final PaymentClient paymentClient;
    private final ModelMapper mapper;

    @Value("${shop.orders.max-items}")
    private int maxItems;

    @Override
    @Transactional
    public Order placeOrder(Long customerId, List<OrderItem> items) {
        validate(items);
        Customer customer = customerRepository.findById(customerId)
                .orElseThrow(() -> new NotFoundException("customer", customerId));
        var order = new Order(customer);
        items.forEach(order::addItem);
        Order saved = orderRepository.save(order);
        paymentClient.charge(customer.getEmail(), saved.total());
        return saved;
    }

    @Override
    public Order findOrder(Long id) {
        return orderRepository.findById(id).orElseThrow(() -> new NotFoundException("order", id));
    }

    @Override
    @Transactional
    public void cancelOrder(Long id) {
        Order order = findOrder(id);
        order.cancel();
        orderRepository.save(order).getStatus();
        mapper.validate();
        lookupLegacy(id).refresh();
    }

    private void validate(List<OrderItem> items) {
        if (items.isEmpty() || items.size() > maxItems || items.stream().anyMatch(i -> i.getPriceCents() < 0)) {
            throw new IllegalArgumentException("bad item count");
        }
    }

    private Object lookupLegacy(Long id) {
        return null;
    }
}
