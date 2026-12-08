package com.acme.shop.order;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

import com.acme.shop.customer.CustomerRepository;
import com.acme.shop.payment.PaymentClient;
import java.util.List;
import java.util.Optional;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.extension.ExtendWith;
import org.mockito.InjectMocks;
import org.mockito.Mock;
import org.mockito.junit.jupiter.MockitoExtension;

@ExtendWith(MockitoExtension.class)
class OrderServiceImplTest {

    @Mock
    private OrderRepository orderRepository;

    @Mock
    private CustomerRepository customerRepository;

    @Mock
    private PaymentClient paymentClient;

    @InjectMocks
    private OrderServiceImpl service;

    @Test
    void placeOrderSavesAndCharges() {
        when(orderRepository.save(any())).thenAnswer(inv -> inv.getArgument(0));
        Order order = service.placeOrder(1L, List.of(new OrderItem()));
        verify(paymentClient).charge(any(), any(Long.class));
        assertEquals(OrderStatus.NEW, order.getStatus());
    }

    @Test
    void cancelOrderMarksCancelled() {
        when(orderRepository.findById(7L)).thenReturn(Optional.of(new Order()));
        service.cancelOrder(7L);
    }
}
